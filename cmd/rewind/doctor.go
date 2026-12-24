package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/rudnibh/rewind/internal/capture"
	"github.com/rudnibh/rewind/internal/config"
)

func runDoctor(cfg config.Config) int {
	fmt.Println("Rewind Doctor")
	fmt.Println("=============")
	failures := 0

	check := func(name string, ok bool, detail string) {
		mark := "[OK]  "
		if !ok {
			mark = "[WARN]"
		}
		fmt.Printf("%s %-20s %s\n", mark, name, detail)
	}
	fail := func(name, detail string) {
		failures++
		fmt.Printf("[FAIL] %-20s %s\n", name, detail)
	}

	if path, err := exec.LookPath("tesseract"); err == nil {
		check("tesseract", true, path)
	} else {
		fail("tesseract", "not found in PATH — install tesseract-ocr")
	}

	provider := capture.AutoProvider()
	if os.Getenv("WAYLAND_DISPLAY") != "" && provider.Name() != "grim" {
		check("screen capture", false, "Wayland detected without grim — install grim for native Wayland capture")
	} else {
		check("screen capture", true, fmt.Sprintf("backend=%s", provider.Name()))
	}

	inspector := capture.AutoInspector()
	check("window inspector", inspector.Name() != "none", fmt.Sprintf("backend=%s", inspector.Name()))

	if fi, err := os.Stat(cfg.DataDir); err == nil {
		perms := fi.Mode().Perm()
		check("data directory", perms&0077 == 0, fmt.Sprintf("%s (mode %o)", cfg.DataDir, perms))
	} else if os.IsNotExist(err) {
		check("data directory", true, fmt.Sprintf("%s (will be created with mode 0700)", cfg.DataDir))
	} else {
		fail("data directory", err.Error())
	}

	if _, err := os.Stat(filepath.Join(cfg.DataDir, "store.check")); err == nil {
		check("vault canary", true, "encrypted store initialized")
	} else {
		check("vault canary", true, "new vault (will initialize on first run)")
	}

	if _, err := os.Stat(cfg.ConfigPath); err == nil {
		check("config file", true, cfg.ConfigPath)
	} else {
		check("config file", true, fmt.Sprintf("defaults active (%s not found)", cfg.ConfigPath))
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err == nil {
		_ = ln.Close()
		check("http port", true, fmt.Sprintf("%s available", cfg.Addr))
	} else {
		// Could be already running Rewind.
		conn, dialErr := net.DialTimeout("tcp", cfg.Addr, 400*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			check("http port", true, fmt.Sprintf("%s currently in use (rewind may be running)", cfg.Addr))
		} else {
			fail("http port", fmt.Sprintf("%s unavailable: %v", cfg.Addr, err))
		}
	}

	if failures > 0 {
		fmt.Printf("\n%d required check(s) failed.\n", failures)
		return 1
	}
	fmt.Println("\nAll required checks passed.")
	return 0
}
