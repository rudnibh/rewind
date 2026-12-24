<div align="center">

# Rewind

**A local-first, privacy-focused, encrypted screen history search engine.**<br>
*Everything you saw, searchable in milliseconds — offline, encrypted at rest, zero cloud.*

<p>
  <img src="https://img.shields.io/badge/Go-1.24%2B-1D356D?style=flat-square&logo=go&logoColor=white" alt="Go 1.24+">
  <img src="https://img.shields.io/badge/Encryption-Argon2id%20%2B%20Secretbox-52366F?style=flat-square" alt="Argon2id + Secretbox">
  <img src="https://img.shields.io/badge/Platform-Wayland%20%7C%20X11%20%7C%20macOS-86396E?style=flat-square" alt="Cross-platform">
  <img src="https://img.shields.io/badge/Telemetry-Zero-C23E73?style=flat-square" alt="Zero telemetry">
</p>

<p>
  <a href="#screenshots">Screenshots</a> ·
  <a href="#highlights">Highlights</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#cli-reference">CLI</a> ·
  <a href="#security">Security</a>
</p>

<br>

<img src="public/homepage.png" alt="Rewind Search View" width="100%">

</div>

---

## Screenshots

<table>
  <tr>
    <td width="33%" align="center" valign="top">
      <img src="public/timeline.png" alt="Rewind Timeline Scrubber" width="100%">
      <br>
      <sub><b>Timeline Scrubber</b> — Filmstrip navigation, activity sparkline, playback speed, and live OCR panel.</sub>
    </td>
    <td width="33%" align="center" valign="top">
      <img src="public/insights.png" alt="Rewind Insights" width="100%">
      <br>
      <sub><b>Insights</b> — Dedup savings, encrypted vault size, hourly activity heatmap, top apps, and storage breakdown.</sub>
    </td>
    <td width="33%" align="center" valign="top">
      <img src="public/settings.png" alt="Rewind Settings and Privacy" width="100%">
      <br>
      <sub><b>Settings &amp; Privacy</b> — Capture cadence, pHash sensitivity, retention limits, and app/title exclusions.</sub>
    </td>
  </tr>
</table>

---

## Highlights

| Capability | Description |
|---|---|
| **Zero plaintext on disk** | Screenshots stay in memory (`tesseract stdin stdout`), thumbnails are encoded in memory, and the Bleve search index persists as an encrypted gzip snapshot (`index.enc`). |
| **Fully offline** | No CDN fonts, no analytics, and no outbound calls. Embedded zero-build UI served strictly on `127.0.0.1` with CSP, `Host`/`Origin` guards, and `Cache-Control: no-store`. |
| **Wayland & X11 native** | Auto-detects `grim` + `hyprctl` / `swaymsg` on Wayland, with `kbinani/screenshot` + `xprop` fallback on X11, macOS, and Windows. |
| **Privacy exclusions** | Automatically skips password managers and private/incognito windows, plus one-click Pause / Resume from the header or CLI. |
| **Highlighted full-text search** | Fuzzy, exact-phrase, app-filtered, and date-range search with HTML-escaped `<mark>` match snippets and a zoomable lightbox viewer. |
| **Interactive timeline** | Scrub through your history with a density sparkline, thumbnail filmstrip, auto-playback (`1×` / `2×` / `4×`), and keyboard shortcuts (`?`). |
| **Dual themes** | Light mode (`#FBEBDA`, `#F8BED7`, `#C092AD`, `#92745B`) and dark mode (`#1D356D`, `#52366F`, `#86396E`, `#C23E73`). |
| **Vault maintenance CLI** | Built-in `rekey` (atomic passphrase rotation), `reindex` (rebuild from encrypted blobs), `export`, `prune`, and `doctor`. |

---

## Architecture

```mermaid
flowchart LR
  A["Capture\n(grim / screenshot)"] --> B["Privacy Gate\n(Exclusions + Pause)"]
  B --> C["pHash Differ\n(Skip idle frames)"]
  C --> D["In-Memory OCR\n(tesseract stdin)"]
  C --> E["Thumbnails\n(480px JPEG)"]
  D --> F["NaCl secretbox\n+ Argon2id Vault"]
  E --> F
  F --> G["In-Memory Bleve\n(index.enc snapshot)"]
  G --> H["Hardened 127.0.0.1 API\n+ Embedded Web UI"]
```

---

## Quick Start

### Requirements

- **Go 1.24+**
- **Tesseract OCR** (`tesseract-ocr` with `eng` language data)
- **Linux Wayland:** `grim` *(plus `hyprctl` or `swaymsg` for active-window metadata)*

### Build & Run

```bash
git clone https://github.com/rudnibh/rewind.git
cd rewind
make build

./rewind doctor   # Verify tesseract, display backend, permissions, and port
./rewind run      # Prompts securely for your vault passphrase (hidden input)
```

Open **http://127.0.0.1:7474** in your browser.

> **Keyboard shortcuts:** `/` search · `1–4` switch views · `← / →` step frames · `Space` play/pause timeline · `Esc` close · `?` cheat sheet

---

## CLI Reference

| Command | Description |
|---|---|
| `rewind run` | Start capture daemon, OCR worker pool, retention pruner, and web UI |
| `rewind run --no-capture` | Browse and search an existing vault without capturing new frames |
| `rewind search <query>` | Full-text search directly from the terminal |
| `rewind status` | Print daemon health, uptime, and capture / dedup metrics |
| `rewind pause` / `resume` | Pause or resume screen capture live |
| `rewind prune` | Trigger retention and disk-quota pruning immediately |
| `rewind rekey` | Atomically rotate the vault passphrase across all encrypted blobs |
| `rewind reindex` | Rebuild `index.enc` from encrypted `.txt.enc` / `.png.enc` blobs on disk |
| `rewind export --out <dir>` | Decrypt and export frames (`--id`, `--query`, `--from`, `--to`, `--with-text`, `--manifest`) |
| `rewind doctor` | Check dependencies, capture backend, vault canary, and HTTP port |
| `rewind service install` | Install hardened `systemd` user unit (Linux) or print `launchd` plist (macOS) |
| `rewind version` | Show build version, commit, and target OS/arch |

---

## Configuration

Stored at `~/.config/rewind/config.toml` and updated automatically when saving from the **Settings** tab:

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

---

## Security

Every sensitive file on disk is sealed with **XSalsa20-Poly1305 (`nacl/secretbox`)** using a key derived from your passphrase via **Argon2id**:

```text
~/.local/share/rewind/          # mode 0700
├── store.salt                  # Non-secret 32-byte random Argon2id salt (0600)
├── store.check                 # Encrypted key-verification canary (0600)
├── index.enc                   # Encrypted, gzip-compressed search index snapshot (0600)
└── frames/YYYY/MM/DD/
    ├── <id>.png.enc            # Encrypted full-resolution screenshot
    ├── <id>.thumb.enc          # Encrypted 480px JPEG thumbnail
    └── <id>.txt.enc            # Encrypted OCR text
```

- Passphrases are never required on the command line (hidden terminal prompt, `--passphrase-file`, `--passphrase-stdin`, or `REWIND_PASSPHRASE`).
- Derived keys are cleared from memory on shutdown.
- Read the full threat model in [SECURITY.md](SECURITY.md).

---

## Development

```bash
make test    # Run all unit and integration tests
make race    # Run tests with the Go race detector
make vet     # Static analysis
make bench   # Run OCR and perceptual diff benchmarks
make cross   # Cross-compile linux/amd64, linux/arm64, darwin/arm64
```

---

<div align="center">
  <sub>Built in idiomatic Go — private, local, and encrypted at rest.</sub>
</div>
