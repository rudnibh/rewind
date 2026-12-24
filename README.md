# Rewind

**A local-first, privacy-focused, encrypted screen history search engine — a calm, trustworthy alternative to Windows Recall.**

Rewind quietly captures meaningful screen changes, extracts text locally via Tesseract, encrypts **everything** at rest with Argon2id + NaCl `secretbox`, and serves a modern pastel-themed **100% offline** web UI on `127.0.0.1:7474`.

## Highlights

- **Zero plaintext on disk:** Screenshots are piped to `tesseract stdin stdout` in memory, thumbnailed in memory, encrypted with `nacl/secretbox`, and indexed inside an in-memory Bleve index persisted as an encrypted gzip snapshot (`index.enc`).
- **Zero outbound network calls:** No CDN fonts, no analytics, no cloud sync. Hardened localhost HTTP server with CSP, `Host`/`Origin` guards, and `Cache-Control: no-store`.
- **Wayland & X11 ready:** Auto-detects `grim` on Wayland (with `hyprctl` / `swaymsg` active-window metadata) and falls back to `kbinani/screenshot` + `xprop` on X11/macOS/Windows.
- **Privacy exclusions built in:** Automatically skips password managers and private/incognito browser windows, plus one-click **Pause/Resume**.
- **Modern Pastel Web UI:** Light *Soft Studio Pastel* default + toggleable *Pastel Dusk* dark theme, full-text highlighted search, interactive **timeline scrubber** with density sparkline & playback, **Insights** heatmap & storage breakdown, live **Settings**, and full keyboard shortcuts (`?`).

## Quick Start

### Requirements
- Go 1.24+
- `tesseract-ocr` (with `eng` language data)
- Linux Wayland: `grim` (and `hyprctl`/`swaymsg` for active-window metadata)

### Build & Run

```bash
make build
./rewind doctor
./rewind run
```

You'll be prompted securely for a vault passphrase (echo disabled). For background services, use `--passphrase-file`, `--passphrase-stdin`, or `REWIND_PASSPHRASE`.

Open **http://127.0.0.1:7474** in your browser.

## CLI Commands

| Command | Description |
|---|---|
| `rewind run` | Start capture daemon, OCR pool, retention pruner, and web UI |
| `rewind run --no-capture` | Browse/search existing encrypted vault without capturing |
| `rewind search <query>` | Search captured frames from the terminal |
| `rewind status` | Print health, uptime, and capture/dedup metrics |
| `rewind pause` / `resume` | Pause or resume capture live |
| `rewind prune` | Trigger retention/quota pruning immediately |
| `rewind rekey` | Atomically rotate the vault passphrase across all encrypted blobs |
| `rewind reindex` | Rebuild `index.enc` from encrypted `.txt.enc`/`.png.enc` blobs on disk |
| `rewind export --out <dir>` | Decrypt & export frames (`--id`, `--query`, `--from`, `--to`, `--with-text`, `--manifest`) |
| `rewind doctor` | Verify Tesseract, capture backend, vault permissions, and port |
| `rewind service install` | Install systemd user service (Linux) or print launchd plist (macOS) |
| `rewind version` | Print build version info |

## Configuration

Stored at `~/.config/rewind/config.toml` (auto-created when saving from the Settings tab):

```toml
addr = "127.0.0.1:7474"
data_dir = "~/.local/share/rewind"
interval = "5s"
phash_threshold = 8
ocr_workers = 4
ocr_lang = "eng"
display = 0
thumb_width = 480
thumb_quality = 78
retention_days = 30
max_storage_gb = 10
excluded_apps = ["1password", "bitwarden", "keepass", "keepassxc", "lastpass", "dashlane", "protonpass"]
excluded_titles = ["private browsing", "incognito", "inprivate"]
log_level = "info"
```

## On-Disk Layout

```text
~/.local/share/rewind/
├── store.salt                  # Non-secret 32-byte random Argon2id salt (0600)
├── store.check                 # Encrypted key-verification canary (0600)
├── index.enc                   # Encrypted, gzip-compressed metadata & OCR index snapshot (0600)
└── frames/YYYY/MM/DD/
    ├── <id>.png.enc            # Encrypted full-resolution screenshot
    ├── <id>.thumb.enc          # Encrypted ~480px JPEG thumbnail
    └── <id>.txt.enc            # Encrypted extracted OCR text
```

## Development

```bash
make test    # Run unit & integration tests
make race    # Run tests with Go race detector
make vet     # Static analysis
make bench   # Run OCR and diff benchmarks
make cross   # Cross-compile linux/amd64, linux/arm64, darwin/arm64
```

See [SECURITY.md](SECURITY.md) for the full threat model.
