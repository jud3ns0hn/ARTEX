package server

import (
	"testing"
	"time"
)

func TestSearchS3IndexFuzzyAndFolders(t *testing.T) {
	idx := &s3SearchIndex{
		fingerprint: "fp",
		builtAt:     time.Now(),
		entries: []s3IndexEntry{
			{name: "db", path: "db", lowerName: "db", lowerPath: "db", dir: true},
			{name: "paperless", path: "db/paperless", lowerName: "paperless", lowerPath: "db/paperless", dir: true},
			{name: "backup-2026.sql.gz", path: "db/paperless/backup-2026.sql.gz", lowerName: "backup-2026.sql.gz", lowerPath: "db/paperless/backup-2026.sql.gz", size: 4096},
			{name: "notes.md", path: "recon/notes.md", lowerName: "notes.md", lowerPath: "recon/notes.md", size: 128},
		},
	}

	hits := searchS3Index(idx, "pprlss", 5, 5)
	if len(hits) != 2 {
		t.Fatalf("expected 2 fuzzy hits (folder + file), got %d: %+v", len(hits), hits)
	}
	if !hits[0].Dir || hits[0].Path != "db/paperless" {
		t.Fatalf("expected folder hit first, got %+v", hits[0])
	}
	if hits[1].Dir || hits[1].Path != "db/paperless/backup-2026.sql.gz" || hits[1].Size != 4096 {
		t.Fatalf("expected file hit second, got %+v", hits[1])
	}

	if empty := searchS3Index(nil, "test", 5, 5); len(empty) != 0 {
		t.Fatalf("expected empty slice for nil index, got %+v", empty)
	}
}
