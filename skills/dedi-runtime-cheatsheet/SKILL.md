---
name: dedi-runtime-cheatsheet
description: "Reference for the dedicated server worker runtime environment: Mullvad zero-leak egress, direct mullvad-proxy port rotation, writable HOME for offline tools, /dev/net/tun + VPN clients, and artex-s3 streaming uploads."
---

# Dedicated Worker Runtime Cheatsheet

Use this reference to avoid trial-and-error in the isolated worker sandbox.

## 1. Egress & Mullvad Proxy Routing
- **Zero-leak default:** All outbound traffic through the platform proxy (`HTTP_PROXY=http://artex-egress-<id>:3128`, `ALL_PROXY=socks5h://artex-egress-<id>:1080`) and direct TUN/UDP routes automatically exits through **Mullvad WireGuard** via the fail-closed gateway. The host IP cannot leak.
- **Explicit IP/country rotation (takes priority, 1 hop):** Connect directly to `mullvad-proxy` (already in `NO_PROXY`):
  - `http://mullvad-proxy:8899` — direct Amsterdam WireGuard exit (fastest, supports UDP).
  - `http://mullvad-proxy:8889` — rotating Mullvad pool.
  - `http://mullvad-proxy:<port>` — specific country/relay port (see `mullvad-proxy-rotation` skill).
- **OAST / DNSLog:** `oast.pro` is reachable through egress when authorized by task scope.

## 2. Writable Paths & Tool `HOME`
- `/workspace` (and `/app/data/tasks/<id>`) is **read-write**; `/app/data` outside your own task is **read-only**.
- Tools that write state/potfiles/caches under `$HOME` (`john`, `hashcat`, `nuclei`, `sqlmap`, `nxc`) should use a writable subdir inside `/workspace`:
  ```bash
  export HOME=/workspace/.home
  mkdir -p "$HOME"
  ```

## 3. VPN / TUN / Network Tools
- `/dev/net/tun` and `CAP_NET_ADMIN` are available (`mknod` is unnecessary).
- Installed VPN & network clients: `openvpn`, `wireproxy`, `wg` (`wireguard-tools`), `ip` (`iproute2`), `openconnect`, `xl2tpd`, `pppd`, `swanctl` (start `charon` daemon first if using strongSwan), `chisel`, `masscan`, `nmap` (task-proxy wrapper).

## 4. Large Deliverables & S3 Streaming (`artex-s3`)
- Do **not** fill `/workspace` with multi-GB archives when uploading to S3. Stream directly with `artex-s3` (transparently encrypted via rclone crypt):
  ```bash
  artex-s3 ls
  tar -cf - /workspace/out | zstd -T0 | artex-s3 put deliverables/out.tar.zst
  artex-s3 get path/on/s3 - | tar -xf -
  ```

## 5. Browser Automation (Playwright + Chromium)
- Headless Chromium is pre-installed at `PLAYWRIGHT_BROWSERS_PATH=/opt/pw-browsers` with a dedicated venv at `/opt/venvs/playwright/bin/python`:
  ```bash
  /opt/venvs/playwright/bin/python -c "
  from playwright.sync_api import sync_playwright
  with sync_playwright() as p:
      b = p.chromium.launch(headless=True, proxy={'server': 'http://mullvad-proxy:8899'})
      page = b.new_page()
      page.goto('https://example.com', wait_until='networkidle')
      print(page.title())
      b.close()
  "
  ```
