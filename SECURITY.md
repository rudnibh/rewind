# Security Model

Rewind is engineered so your screen history stays private, local, and encrypted at rest.

## Guarantees
- **Key derivation:** Passphrase → `argon2id` (1 pass, 64 MiB memory, 4 threads, 32-byte random salt) → 32-byte key.
- **Authenticated encryption:** Every screenshot (`.png.enc`), thumbnail (`.thumb.enc`), OCR text blob (`.txt.enc`), key canary (`store.check`), and search index snapshot (`index.enc`) is sealed with `golang.org/x/crypto/nacl/secretbox` (XSalsa20-Poly1305) using a fresh 24-byte random nonce per write.
- **Zero plaintext disk staging:** Screen capture encodes PNG bytes in memory and pipes them straight into `tesseract stdin stdout`. No unencrypted temp images or unencrypted search index files are written to disk.
- **Atomic writes & strict perms:** Data directories use `0700`; files use `0600` written via sibling temp file + `fsync` + `rename`.
- **Key canary:** Wrong passphrases fail fast at startup against `store.check`.
- **Local-only server hardening:**
  - Bound to `127.0.0.1` by default.
  - `Host` allowlist (`127.0.0.1`, `localhost`, `[::1]`) defeats DNS rebinding.
  - `Origin` and `Sec-Fetch-Site` guards protect mutating endpoints against CSRF.
  - Strict `Content-Security-Policy` blocks external scripts, fonts, styles, and connections.
  - `Cache-Control: no-store` prevents browsers from caching decrypted screenshots to disk.
  - Safe DOM rendering in the web UI prevents XSS from untrusted OCR text (e.g., `<script>` tags on screen).
  - Frame IDs are validated against `^[a-zA-Z0-9_-]{1,80}$` to prevent path traversal.
- **Memory hygiene:** Derived keys are zeroed on clean shutdown via `clear()`.

## Out of Scope / Known Tradeoffs
- **While unlocked**, decrypted metadata and the Bleve search index reside in process RAM. Use full-disk encryption and encrypted swap (or disable swap) on shared machines.
- **Local root/malware** with access to the running user's memory can inspect the unlocked vault.
- **Lost passphrase:** There is no recovery backdoor or reset mechanism.
- Avoid passing secrets via `--passphrase` CLI flag; use the interactive prompt, `REWIND_PASSPHRASE`, or a `0600` `--passphrase-file`.
