package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rudnibh/rewind/internal/config"
	"github.com/rudnibh/rewind/internal/store"
)

func cmdRekey(args []string) int {
	fs := flag.NewFlagSet("rekey", flag.ContinueOnError)
	defaults := config.Default()

	configPath := fs.String("config", defaults.ConfigPath, "path to config.toml")
	dataDir := fs.String("data-dir", "", "vault directory")
	addr := fs.String("addr", "", "local rewind address to check if running")
	passFile := fs.String("passphrase-file", "", "path to file containing current passphrase")
	passStdin := fs.Bool("passphrase-stdin", false, "read current passphrase from stdin")
	newPassFile := fs.String("new-passphrase-file", "", "path to file containing new passphrase")
	force := fs.Bool("force", false, "proceed even if rewind appears to be running")

	if err := fs.Parse(args); err != nil {
		return 1
	}

	cfg, err := config.LoadFile(*configPath, defaults)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}
	if *addr != "" {
		cfg.Addr = *addr
	}

	if !*force && isDaemonRunning(cfg.Addr) {
		fmt.Fprintf(os.Stderr, "rewind appears to be running at %s — stop it first before rekeying (or pass --force)\n", cfg.Addr)
		return 1
	}

	oldPass, err := resolvePassphrase(passphraseOpts{file: *passFile, stdin: *passStdin})
	if err != nil {
		fmt.Fprintf(os.Stderr, "current passphrase: %v\n", err)
		return 1
	}

	newPass, err := resolveNewPassphrase(*newPassFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "new passphrase: %v\n", err)
		return 1
	}

	fmt.Fprintf(os.Stderr, "Re-encrypting vault at %s ...\n", cfg.DataDir)
	stats, err := store.RekeyVault(cfg.DataDir, oldPass, newPass)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rekey failed: %v\n", err)
		return 1
	}
	fmt.Printf("Rekey complete: %d encrypted file(s) rotated (%d indexed frame(s)).\n", stats.FilesRekeyed, stats.Frames)
	return 0
}

func cmdReindex(args []string) int {
	fs := flag.NewFlagSet("reindex", flag.ContinueOnError)
	defaults := config.Default()

	configPath := fs.String("config", defaults.ConfigPath, "path to config.toml")
	dataDir := fs.String("data-dir", "", "vault directory")
	addr := fs.String("addr", "", "local rewind address to check if running")
	passFile := fs.String("passphrase-file", "", "path to file containing vault passphrase")
	passStdin := fs.Bool("passphrase-stdin", false, "read vault passphrase from stdin")
	force := fs.Bool("force", false, "proceed even if rewind appears to be running")

	if err := fs.Parse(args); err != nil {
		return 1
	}

	cfg, err := config.LoadFile(*configPath, defaults)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}
	if *addr != "" {
		cfg.Addr = *addr
	}

	if !*force && isDaemonRunning(cfg.Addr) {
		fmt.Fprintf(os.Stderr, "rewind appears to be running at %s — stop it first before reindexing (or pass --force)\n", cfg.Addr)
		return 1
	}

	pass, err := resolvePassphrase(passphraseOpts{file: *passFile, stdin: *passStdin})
	if err != nil {
		fmt.Fprintf(os.Stderr, "unlock failed: %v\n", err)
		return 1
	}

	enc, err := store.NewEncryptor(cfg.DataDir, pass)
	if err != nil {
		fmt.Fprintf(os.Stderr, "unlock failed: %v\n", err)
		return 1
	}
	defer enc.Zero()

	stats, err := store.ReindexVault(cfg.DataDir, enc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reindex failed: %v\n", err)
		return 1
	}
	fmt.Printf("Reindex complete: %d frame(s) indexed (%d metadata preserved, %d skipped).\n",
		stats.FramesIndexed, stats.PreservedMeta, stats.Skipped)
	return 0
}

func cmdExport(args []string) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	defaults := config.Default()

	configPath := fs.String("config", defaults.ConfigPath, "path to config.toml")
	dataDir := fs.String("data-dir", "", "vault directory")
	outDir := fs.String("out", "", "output directory for exported files (required)")
	frameID := fs.String("id", "", "export a single frame by ID")
	query := fs.String("query", "", "export frames matching full-text query")
	fromStr := fs.String("from", "", "start date/time (YYYY-MM-DD or RFC3339)")
	toStr := fs.String("to", "", "end date/time (YYYY-MM-DD or RFC3339)")
	withText := fs.Bool("with-text", false, "also write <id>.txt OCR sidecar files")
	manifest := fs.Bool("manifest", false, "write manifest.json metadata file")
	passFile := fs.String("passphrase-file", "", "path to file containing vault passphrase")
	passStdin := fs.Bool("passphrase-stdin", false, "read vault passphrase from stdin")

	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *outDir == "" {
		fmt.Fprintln(os.Stderr, "usage: rewind export --out <dir> [--id ID | --query TEXT | --from DATE --to DATE] [--with-text] [--manifest]")
		return 1
	}

	cfg, err := config.LoadFile(*configPath, defaults)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}

	from, err := parseCLITime(*fromStr, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid --from: %v\n", err)
		return 1
	}
	to, err := parseCLITime(*toStr, true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid --to: %v\n", err)
		return 1
	}

	pass, err := resolvePassphrase(passphraseOpts{file: *passFile, stdin: *passStdin})
	if err != nil {
		fmt.Fprintf(os.Stderr, "unlock failed: %v\n", err)
		return 1
	}

	enc, err := store.NewEncryptor(cfg.DataDir, pass)
	if err != nil {
		fmt.Fprintf(os.Stderr, "unlock failed: %v\n", err)
		return 1
	}
	defer enc.Zero()

	s, err := store.NewDiskStore(cfg.DataDir, enc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open store: %v\n", err)
		return 1
	}
	defer s.Close()

	res, err := s.ExportFrames(store.ExportOptions{
		OutDir:   *outDir,
		ID:       *frameID,
		Query:    *query,
		From:     from,
		To:       to,
		WithText: *withText,
		Manifest: *manifest,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "export failed: %v\n", err)
		return 1
	}
	fmt.Printf("Exported %d frame(s) to %s (mode 0700/0600 — plaintext!)\n", res.Exported, res.OutDir)
	return 0
}

func resolveNewPassphrase(file string) (string, error) {
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read new passphrase file: %w", err)
		}
		p := strings.TrimSpace(string(data))
		if p == "" {
			return "", errors.New("new passphrase file is empty")
		}
		return p, nil
	}
	if env := os.Getenv("REWIND_NEW_PASSPHRASE"); env != "" {
		return env, nil
	}
	fd := int(os.Stdin.Fd())
	if !isTerminal(fd) {
		return "", errors.New("new passphrase required (set REWIND_NEW_PASSPHRASE or --new-passphrase-file)")
	}
	fmt.Fprint(os.Stderr, "Enter NEW vault passphrase: ")
	p1, err := readHiddenPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if p1 == "" {
		return "", errors.New("new passphrase cannot be empty")
	}
	fmt.Fprint(os.Stderr, "Confirm NEW vault passphrase: ")
	p2, err := readHiddenPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if p1 != p2 {
		return "", errors.New("passphrases do not match")
	}
	return p1, nil
}

func isDaemonRunning(addr string) bool {
	client := http.Client{Timeout: 400 * time.Millisecond}
	res, err := client.Get("http://" + addr + "/api/health")
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func parseCLITime(raw string, endOfDay bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		if endOfDay {
			return t.Add(24*time.Hour - time.Nanosecond), nil
		}
		return t, nil
	}
	return time.Time{}, fmt.Errorf("expected YYYY-MM-DD or RFC3339, got %q", raw)
}
