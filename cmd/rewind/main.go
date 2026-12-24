package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rudnibh/rewind/internal/capture"
	"github.com/rudnibh/rewind/internal/config"
	"github.com/rudnibh/rewind/internal/diff"
	"github.com/rudnibh/rewind/internal/ocr"
	"github.com/rudnibh/rewind/internal/prune"
	"github.com/rudnibh/rewind/internal/server"
	"github.com/rudnibh/rewind/internal/store"
)

// Populated at build time via -ldflags.
var (
	version   = "dev"
	commit    = "none"
	buildDate = "unknown"
)

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}

	switch cmd {
	case "run", "start", "serve":
		os.Exit(cmdRun(args))
	case "search":
		os.Exit(cmdSearch(args))
	case "status":
		os.Exit(cmdStatus(args))
	case "pause":
		os.Exit(cmdToggleCapture(args, true))
	case "resume":
		os.Exit(cmdToggleCapture(args, false))
	case "prune":
		os.Exit(cmdPrune(args))
	case "rekey":
		os.Exit(cmdRekey(args))
	case "reindex":
		os.Exit(cmdReindex(args))
	case "export":
		os.Exit(cmdExport(args))
	case "doctor":
		os.Exit(cmdDoctor(args))
	case "service":
		os.Exit(cmdService(args))
	case "version":
		fmt.Printf("rewind %s (commit %s, built %s, %s/%s)\n", version, commit, buildDate, runtime.GOOS, runtime.GOARCH)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Rewind — local-first, encrypted screen history search

Usage:
  rewind [run] [flags]        Start capture daemon + web UI (default)
  rewind search <query>       Search captured frames via local API
  rewind status               Show running daemon status and stats
  rewind pause                Pause screen capture
  rewind resume               Resume screen capture
  rewind prune                Run retention cleanup via local API
  rewind rekey                Rotate vault passphrase (atomic re-encryption)
  rewind reindex              Rebuild encrypted search index from frame blobs
  rewind export --out <dir>   Decrypt & export frames (supports --id/--query/--from/--to)
  rewind doctor               Verify dependencies, vault, and display backend
  rewind service install      Print/install OS background service unit
  rewind version              Show build version information`)
}

func parseCommonFlags(name string, args []string) (config.Config, passphraseOpts, bool, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	defaults := config.Default()

	configPath := fs.String("config", defaults.ConfigPath, "path to config.toml")
	addr := fs.String("addr", "", "local HTTP bind address (default 127.0.0.1:7474)")
	dataDir := fs.String("data-dir", "", "directory for encrypted frames and index")
	interval := fs.Duration("interval", 0, "capture interval (e.g. 5s)")
	logLevel := fs.String("log-level", "", "log verbosity: debug, info, warn, error")
	noCapture := fs.Bool("no-capture", false, "serve web UI and search without capturing new frames")

	passFile := fs.String("passphrase-file", "", "path to file containing vault passphrase")
	passStdin := fs.Bool("passphrase-stdin", false, "read vault passphrase from stdin")
	passFlag := fs.String("passphrase", "", "deprecated: pass passphrase via flag (prefer interactive prompt or --passphrase-file)")

	if err := fs.Parse(args); err != nil {
		return config.Config{}, passphraseOpts{}, false, err
	}

	cfg, err := config.LoadFile(*configPath, defaults)
	if err != nil {
		return config.Config{}, passphraseOpts{}, false, err
	}
	if *addr != "" {
		cfg.Addr = *addr
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}
	if *interval > 0 {
		cfg.Interval = *interval
	}
	if *logLevel != "" {
		cfg.LogLevel = *logLevel
	}
	cfg.SyncDuration()

	if err := cfg.Validate(); err != nil {
		return config.Config{}, passphraseOpts{}, false, err
	}
	return cfg, passphraseOpts{file: *passFile, stdin: *passStdin, flag: *passFlag}, *noCapture, nil
}

type settingsManager struct {
	mu       sync.RWMutex
	cfg      config.Config
	capturer *capture.Capturer
}

func (m *settingsManager) Get() config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

func (m *settingsManager) Update(next config.Config) (config.Config, error) {
	if err := next.Validate(); err != nil {
		return config.Config{}, err
	}
	if next.ConfigPath != "" {
		if err := config.SaveFile(next.ConfigPath, next); err != nil {
			return config.Config{}, fmt.Errorf("persist config: %w", err)
		}
	}
	m.mu.Lock()
	m.cfg = next
	m.mu.Unlock()

	if m.capturer != nil {
		m.capturer.SetInterval(next.Interval)
		m.capturer.SetDiffer(diff.NewPHash(next.PHashThreshold))
		m.capturer.SetExclusions(next.ExcludedApps, next.ExcludedTitles)
	}
	return next, nil
}

func cmdRun(args []string) int {
	cfg, passOpts, noCapture, err := parseCommonFlags("run", args)
	if err != nil {
		slog.Error("invalid arguments", "err", err)
		return 1
	}

	logger := newLogger(cfg.LogLevel)
	passphrase, err := resolvePassphrase(passOpts)
	if err != nil {
		logger.Error("unlock failed", "err", err)
		return 1
	}

	enc, err := store.NewEncryptor(cfg.DataDir, passphrase)
	if err != nil {
		logger.Error("init encryptor", "err", err)
		return 1
	}
	defer enc.Zero()

	s, err := store.NewDiskStore(cfg.DataDir, enc)
	if err != nil {
		logger.Error("init store", "err", err)
		return 1
	}
	defer func() {
		if err := s.Close(); err != nil {
			logger.Error("close store", "err", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	jobs := make(chan ocr.Job, 32)
	d := diff.NewPHash(cfg.PHashThreshold)
	c := capture.New(capture.Options{
		Interval:       cfg.Interval,
		Display:        cfg.Display,
		ExcludedApps:   cfg.ExcludedApps,
		ExcludedTitles: cfg.ExcludedTitles,
		Logger:         logger,
		Differ:         d,
		Jobs:           jobs,
	})
	if noCapture {
		c.Pause()
	}

	sm := &settingsManager{cfg: cfg, capturer: c}

	logger.Info("rewind starting",
		"version", version,
		"addr", cfg.Addr,
		"interval", cfg.Interval,
		"dataDir", cfg.DataDir,
		"workers", cfg.OCRWorkers,
		"noCapture", noCapture,
	)

	// Start OCR worker pool (drains until jobs channel is closed).
	ocrWorker := ocr.NewWithOptions(ocr.Options{
		Workers:      cfg.OCRWorkers,
		Lang:         cfg.OCRLang,
		ThumbWidth:   cfg.ThumbWidth,
		ThumbQuality: cfg.ThumbQuality,
	}, s)
	errs := ocrWorker.Run(context.Background(), jobs)
	ocrDone := make(chan struct{})
	go func() {
		defer close(ocrDone)
		for err := range errs {
			logger.Error("ocr error", "err", err)
		}
	}()

	// Start retention & snapshot flush background service.
	pruner := prune.New(s, logger, func() (int, int64) {
		cur := sm.Get()
		return cur.RetentionDays, cur.MaxStorageBytes()
	})
	pruneDone := make(chan struct{})
	go func() {
		defer close(pruneDone)
		pruner.Run(ctx)
	}()

	// Start local HTTP server & embedded UI.
	srv := server.New(server.Options{
		Store:    s,
		Capture:  c,
		Settings: sm,
		Addr:     cfg.Addr,
		Version:  version,
		Logger:   logger,
	})
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		if err := srv.Run(ctx); err != nil {
			logger.Error("server error", "err", err)
		}
	}()

	// Block in capture loop until interrupted.
	_ = c.Run(ctx)

	// Graceful drain sequence: close jobs -> wait OCR -> wait server & pruner -> store.Close via defer.
	logger.Info("draining queued OCR jobs")
	close(jobs)
	select {
	case <-ocrDone:
	case <-time.After(15 * time.Second):
		logger.Warn("timed out waiting for OCR workers")
	}
	<-pruneDone
	<-srvDone

	logger.Info("shutdown complete")
	return 0
}

func cmdSearch(args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	defaults := config.Default()
	addr := fs.String("addr", defaults.Addr, "local rewind address")
	limit := fs.Int("limit", 15, "max results")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	q := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if q == "" {
		fmt.Fprintln(os.Stderr, "usage: rewind search <query>")
		return 1
	}

	u := fmt.Sprintf("http://%s/api/search?q=%s&limit=%d", *addr, url.QueryEscape(q), *limit)
	res, err := http.Get(u)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to reach rewind at %s: %v\n", *addr, err)
		return 1
	}
	defer res.Body.Close()

	var payload store.SearchResult
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
		fmt.Fprintf(os.Stderr, "decode response: %v\n", err)
		return 1
	}
	if len(payload.Hits) == 0 {
		fmt.Println("No matches found.")
		return 0
	}
	fmt.Printf("%d match(es) (%d ms)\n\n", payload.Total, payload.TookMS)
	for _, h := range payload.Hits {
		app := h.Frame.AppName
		if app == "" {
			app = "unknown"
		}
		fmt.Printf("[%s] (%s) %s\n  %s\n\n",
			h.Frame.Timestamp.Local().Format("2006-01-02 15:04:05"),
			app,
			h.Frame.ID,
			h.Snippet,
		)
	}
	return 0
}

func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	addr := fs.String("addr", config.Default().Addr, "local rewind address")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	res, err := http.Get("http://" + *addr + "/api/health")
	if err != nil {
		fmt.Fprintf(os.Stderr, "rewind is not reachable at %s: %v\n", *addr, err)
		return 1
	}
	defer res.Body.Close()
	var data map[string]any
	if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
		fmt.Fprintf(os.Stderr, "decode status: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(data)
	return 0
}

func cmdToggleCapture(args []string, pause bool) int {
	action := "resume"
	if pause {
		action = "pause"
	}
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	addr := fs.String("addr", config.Default().Addr, "local rewind address")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	req, _ := http.NewRequest(http.MethodPost, "http://"+*addr+"/api/capture/"+action, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to %s capture: %v\n", action, err)
		return 1
	}
	_ = res.Body.Close()
	fmt.Printf("Capture %sd.\n", action)
	return 0
}

func cmdPrune(args []string) int {
	fs := flag.NewFlagSet("prune", flag.ContinueOnError)
	addr := fs.String("addr", config.Default().Addr, "local rewind address")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	req, _ := http.NewRequest(http.MethodPost, "http://"+*addr+"/api/prune", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "prune failed: %v\n", err)
		return 1
	}
	defer res.Body.Close()
	var out struct {
		Removed int `json:"removed"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	fmt.Printf("Pruned %d frame(s).\n", out.Removed)
	return 0
}

func cmdDoctor(args []string) int {
	cfg, _, _, err := parseCommonFlags("doctor", args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	return runDoctor(cfg)
}

func cmdService(args []string) int {
	sub := "print"
	if len(args) > 0 {
		sub = args[0]
	}
	exe, _ := os.Executable()
	if runtime.GOOS == "darwin" {
		fmt.Printf(`Save to ~/Library/LaunchAgents/com.rewind.agent.plist:

<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.rewind.agent</string>
  <key>ProgramArguments</key><array>
    <string>%s</string><string>run</string><string>--passphrase-file</string><string>~/.config/rewind/passphrase</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
`, exe)
		return 0
	}

	unit := fmt.Sprintf(`[Unit]
Description=Rewind — Local encrypted screen history daemon
After=graphical-session.target

[Service]
Type=simple
ExecStart=%s run --passphrase-file %%h/.config/rewind/passphrase
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ReadWritePaths=%%h/.local/share/rewind %%h/.config/rewind

[Install]
WantedBy=default.target
`, exe)

	if sub == "install" {
		targetDir := filepath.Join(os.Getenv("HOME"), ".config", "systemd", "user")
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir: %v\n", err)
			return 1
		}
		target := filepath.Join(targetDir, "rewind.service")
		if err := os.WriteFile(target, []byte(unit), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "write unit: %v\n", err)
			return 1
		}
		fmt.Printf("Installed %s\nEnable with:\n  systemctl --user daemon-reload && systemctl --user enable --now rewind.service\n", target)
		return 0
	}

	fmt.Print(unit)
	return 0
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}
