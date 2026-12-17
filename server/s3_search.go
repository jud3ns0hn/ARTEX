package server

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/Autumn-27/artex/rclonecrypt"
)

const (
	defaultS3IndexMaxEntries = 200_000
	s3IndexPartialBatch      = 2_000
	s3IndexPartialDelay      = 180 * time.Millisecond
	s3IndexTTL               = 5 * time.Minute
	s3IndexBuildBudget       = 90 * time.Second
)

type s3IndexEntry struct {
	name      string
	path      string
	lowerName string
	lowerPath string
	size      int64
	dir       bool
}

type s3SearchIndex struct {
	fingerprint string
	builtAt     time.Time
	entries     []s3IndexEntry
}

type s3SearchIndexCache struct {
	mu           sync.Mutex
	idx          *s3SearchIndex
	partial      *s3SearchIndex
	building     bool
	partialReady chan struct{}
	ready        chan struct{}
}

func (c *s3SearchIndexCache) invalidate() {
	c.mu.Lock()
	c.idx = nil
	c.partial = nil
	c.mu.Unlock()
}

func s3IndexFingerprint(cfg s3StorageConfig) string {
	return cfg.Endpoint + "|" + cfg.Region + "|" + cfg.Bucket + "|" + cfg.Prefix + "|" +
		cfg.CryptFilenameEncryption + "|" + cfg.CryptFilenameEncoding + "|" +
		boolStr(cfg.CryptEnabled) + "|" + boolStr(cfg.CryptDirectoryNameEncryption)
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// get returns the best available S3 search index and reports whether a full
// background index build is still running.
func (c *s3SearchIndexCache) get(reqCtx, buildCtx context.Context, rt *s3Runtime) (*s3SearchIndex, bool) {
	fp := s3IndexFingerprint(rt.cfg)

	c.mu.Lock()
	if c.idx != nil && c.idx.fingerprint == fp {
		cur := c.idx
		if time.Since(cur.builtAt) >= s3IndexTTL && !c.building {
			c.building = true
			go c.rebuild(buildCtx, rt, fp, nil, nil)
		}
		c.mu.Unlock()
		return cur, false
	}

	if c.partial != nil && c.partial.fingerprint == fp {
		snap := c.partial
		c.mu.Unlock()
		return snap, true
	}

	if !c.building {
		c.building = true
		c.partialReady = make(chan struct{})
		c.ready = make(chan struct{})
		go c.rebuild(buildCtx, rt, fp, c.partialReady, c.ready)
	}
	partialCh := c.partialReady
	readyCh := c.ready
	c.mu.Unlock()

	timer := time.NewTimer(s3IndexPartialDelay)
	defer timer.Stop()

	select {
	case <-readyCh:
	case <-partialCh:
	case <-timer.C:
	case <-reqCtx.Done():
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idx != nil && c.idx.fingerprint == fp {
		return c.idx, false
	}
	if c.partial != nil && c.partial.fingerprint == fp {
		return c.partial, c.building
	}
	return nil, c.building
}

func (c *s3SearchIndexCache) rebuild(parentCtx context.Context, rt *s3Runtime, fp string, partialCh, readyCh chan struct{}) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, s3IndexBuildBudget)
	defer cancel()

	var partialOnce sync.Once
	signalPartial := func() {
		if partialCh != nil {
			partialOnce.Do(func() { close(partialCh) })
		}
	}

	basePrefix, err := rt.buildKey("", true)
	if err != nil {
		c.finishBuild(nil, readyCh, signalPartial)
		return
	}

	entries := make([]s3IndexEntry, 0, 512)
	seenDirs := make(map[string]struct{}, 256)
	dirSegCache := make(map[string]string, 256)

	publishPartial := func() {
		snap := make([]s3IndexEntry, len(entries))
		copy(snap, entries)
		c.mu.Lock()
		c.partial = &s3SearchIndex{
			fingerprint: fp,
			builtAt:     time.Now(),
			entries:     snap,
		}
		c.mu.Unlock()
		signalPartial()
	}

	var token *string
	nextPartial := s3IndexPartialBatch
	for len(entries) < defaultS3IndexMaxEntries {
		if ctx.Err() != nil {
			break
		}
		out, err := rt.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(rt.cfg.Bucket),
			Prefix:            aws.String(basePrefix),
			MaxKeys:           aws.Int32(1000),
			ContinuationToken: token,
		})
		if err != nil {
			break
		}
		for _, obj := range out.Contents {
			if len(entries) >= defaultS3IndexMaxEntries {
				break
			}
			rawRel := strings.TrimPrefix(aws.ToString(obj.Key), basePrefix)
			if rawRel == "" {
				continue
			}
			isDirMarker := strings.HasSuffix(rawRel, "/")
			if isDirMarker {
				rawRel = strings.TrimSuffix(rawRel, "/")
				if rawRel == "" {
					continue
				}
			}

			parts := strings.Split(rawRel, "/")
			dirSegCount := len(parts) - 1
			if isDirMarker {
				dirSegCount = len(parts)
			}
			decParts := make([]string, len(parts))
			for i := 0; i < dirSegCount; i++ {
				seg := parts[i]
				if rt.cipher != nil {
					if cached, ok := dirSegCache[seg]; ok {
						decParts[i] = cached
					} else {
						dec := seg
						if d, decErr := rt.cipher.DecryptDirSegment(seg); decErr == nil && d != "" {
							dec = d
						}
						dirSegCache[seg] = dec
						decParts[i] = dec
					}
				} else {
					decParts[i] = seg
				}
			}

			// Index every unique ancestor folder (and empty folder markers) so users
			// can fuzzy-search S3 folders too.
			curDir := ""
			for i := 0; i < dirSegCount; i++ {
				seg := decParts[i]
				if seg == "" {
					continue
				}
				if curDir == "" {
					curDir = seg
				} else {
					curDir += "/" + seg
				}
				if _, exists := seenDirs[curDir]; !exists {
					seenDirs[curDir] = struct{}{}
					entries = append(entries, s3IndexEntry{
						name:      seg,
						path:      curDir,
						lowerName: strings.ToLower(seg),
						lowerPath: strings.ToLower(curDir),
						dir:       true,
					})
					if len(entries) >= defaultS3IndexMaxEntries {
						break
					}
				}
			}
			if isDirMarker || len(entries) >= defaultS3IndexMaxEntries {
				if len(entries) >= nextPartial {
					publishPartial()
					nextPartial = len(entries) + s3IndexPartialBatch
				}
				continue
			}

			lastSeg := parts[len(parts)-1]
			fileName := lastSeg
			size := aws.ToInt64(obj.Size)
			if rt.cipher != nil {
				if d, decErr := rt.cipher.DecryptFileSegment(lastSeg); decErr == nil && d != "" {
					fileName = d
				}
				if plainSize, szErr := rclonecrypt.DecryptedSize(size); szErr == nil {
					size = plainSize
				}
			}
			decParts[len(parts)-1] = fileName

			fullPath := strings.Join(decParts, "/")
			entries = append(entries, s3IndexEntry{
				name:      fileName,
				path:      fullPath,
				lowerName: strings.ToLower(fileName),
				lowerPath: strings.ToLower(fullPath),
				size:      size,
				dir:       false,
			})

			if len(entries) >= nextPartial {
				publishPartial()
				nextPartial = len(entries) + s3IndexPartialBatch
			}
		}

		if !aws.ToBool(out.IsTruncated) || out.NextContinuationToken == nil {
			break
		}
		token = out.NextContinuationToken
	}

	built := &s3SearchIndex{
		fingerprint: fp,
		builtAt:     time.Now(),
		entries:     entries,
	}
	c.finishBuild(built, readyCh, signalPartial)
}

func (c *s3SearchIndexCache) finishBuild(built *s3SearchIndex, readyCh chan struct{}, signalPartial func()) {
	c.mu.Lock()
	if built != nil {
		c.idx = built
	}
	c.partial = nil
	c.building = false
	c.mu.Unlock()
	signalPartial()
	if readyCh != nil {
		close(readyCh)
	}
}

func searchS3Index(idx *s3SearchIndex, query string, dirLimit, fileLimit int) []fileSearchHit {
	if idx == nil || len(idx.entries) == 0 {
		return []fileSearchHit{}
	}
	q := strings.ToLower(strings.TrimSpace(truncateRunes(query, maxSearchQueryRunes)))
	if q == "" {
		return []fileSearchHit{}
	}
	qRunes := []rune(q)
	qParts := strings.Fields(q)
	if len(qParts) > maxSearchTokens {
		qParts = qParts[:maxSearchTokens]
	}

	type scored struct {
		hit   fileSearchHit
		score int
	}
	var dirHits []scored
	var fileHits []scored

	for _, e := range idx.entries {
		nameScore, nameOK := fuzzyScoreLower(q, qRunes, qParts, e.lowerName, 0)
		pathScore, pathOK := fuzzyScoreLower(q, qRunes, qParts, e.lowerPath, nameScore)
		best := nameScore
		if nameOK {
			best += 80
		}
		if pathOK && pathScore > best {
			best = pathScore
		}
		if !nameOK && !pathOK {
			continue
		}
		item := scored{
			hit: fileSearchHit{
				Name: e.name,
				Path: e.path,
				Dir:  e.dir,
				Size: e.size,
			},
			score: best,
		}
		if e.dir {
			dirHits = append(dirHits, item)
		} else {
			fileHits = append(fileHits, item)
		}
	}

	sortScored := func(list []scored) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].score != list[j].score {
				return list[i].score > list[j].score
			}
			if len(list[i].hit.Path) != len(list[j].hit.Path) {
				return len(list[i].hit.Path) < len(list[j].hit.Path)
			}
			return list[i].hit.Path < list[j].hit.Path
		})
	}
	sortScored(dirHits)
	sortScored(fileHits)

	if len(dirHits) > dirLimit {
		dirHits = dirHits[:dirLimit]
	}
	if len(fileHits) > fileLimit {
		fileHits = fileHits[:fileLimit]
	}

	out := make([]fileSearchHit, 0, len(dirHits)+len(fileHits))
	for _, h := range dirHits {
		out = append(out, h.hit)
	}
	for _, h := range fileHits {
		out = append(out, h.hit)
	}
	return out
}

// s3Search queries the cached S3 object/folder index when S3 Storage is configured.
// Returns an empty slice without errors when S3 is not configured.
func (s *Server) s3Search(ctx context.Context, query string, dirLimit, fileLimit int) ([]fileSearchHit, bool) {
	if s.m == nil || s.m.PG() == nil {
		return []fileSearchHit{}, false
	}
	rt, err := s.getS3Runtime(ctx)
	if err != nil || rt == nil {
		return []fileSearchHit{}, false
	}
	buildCtx := s.ctx
	if buildCtx == nil {
		buildCtx = context.Background()
	}
	idx, indexing := s.s3SearchIdx.get(ctx, buildCtx, rt)
	if idx == nil {
		return []fileSearchHit{}, indexing
	}
	return searchS3Index(idx, query, dirLimit, fileLimit), indexing
}
