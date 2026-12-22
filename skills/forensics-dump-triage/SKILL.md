---
name: forensics-dump-triage
description: "Fast offline triage of large dumps, archives, mailboxes, PDFs, SQLite DBs, and structured logs using ripgrep, duckdb, gitleaks, readpst, pdftotext, tesseract, 7z, and keepassxc-cli."
---

# Large-Dump & Forensics Triage

Prefer fast native CLI tools over slow Python loops when triaging large offline corpora in `/workspace` or `/app/data`.

## 1. Fast Text & Secret Search
- **Regex search across trees (`rg`):**
  ```bash
  rg -n -i --max-count 50 -S 'password|secret|token|BEGIN .* PRIVATE KEY' /workspace/target
  ```
- **Structured secret scanning (`gitleaks`):**
  ```bash
  gitleaks detect --no-git --source /workspace/target --report-format json --report-path /workspace/gitleaks.json
  ```

## 2. Massive CSV / JSONL / Parquet Analysis (`duckdb`)
Query multi-GB CSV, JSONL, or Parquet files in milliseconds without loading them into Python RAM:
```bash
duckdb -c "SELECT count(*), count(DISTINCT email) FROM read_json_auto('/workspace/dump.jsonl');"
duckdb -c "COPY (SELECT * FROM read_csv_auto('/workspace/users.csv') WHERE role='admin') TO '/workspace/admins.csv' (HEADER, DELIMITER ',');"
```

## 3. Archives, Mailboxes, Documents & Key Stores
- **Archives (`7z`):** List before extracting (`7z l archive.7z`); extract only needed paths (`7z x archive.7z -o/workspace/out "*.conf" "*.env"`).
- **Outlook PST/OST (`readpst`):**
  ```bash
  mkdir -p /workspace/pst_out && readpst -o /workspace/pst_out -D -M /workspace/mail.pst
  ```
- **PDFs & Images (`pdftotext`, `tesseract`):**
  ```bash
  pdftotext -layout doc.pdf - | rg -n -i 'vpn|password|credential'
  tesseract scan.png stdout 2>/dev/null
  ```
- **SQLite (`sqlite3`):**
  ```bash
  sqlite3 -readonly /workspace/app.db ".tables"
  sqlite3 -readonly -header -csv /workspace/app.db "SELECT * FROM users LIMIT 20;"
  ```
- **KeePass (`pykeepass` / `keepass2john`):**
  ```bash
  python3 -c "from pykeepass import PyKeePass; kp=PyKeePass('vault.kdbx', password='$PASS'); print([(e.title, e.username, e.password) for e in kp.entries])"
  ```

## 4. Credential Cracking (`john`, `hashcat`)
Always point `HOME` to `/workspace/.home` so potfiles and session state are writable:
```bash
export HOME=/workspace/.home && mkdir -p "$HOME"
john --wordlist=/opt/wordlists/rockyou.txt hashes.txt
```
