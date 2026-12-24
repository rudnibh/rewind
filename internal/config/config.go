package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime configuration for Rewind.
type Config struct {
	Addr           string        `json:"addr"`
	DataDir        string        `json:"data_dir"`
	ConfigPath     string        `json:"config_path,omitempty"`
	Interval       time.Duration `json:"-"`
	IntervalSec    int           `json:"interval_seconds"`
	PHashThreshold int           `json:"phash_threshold"`
	OCRWorkers     int           `json:"ocr_workers"`
	OCRLang        string        `json:"ocr_lang"`
	Display        int           `json:"display"`
	ThumbWidth     int           `json:"thumb_width"`
	ThumbQuality   int           `json:"thumb_quality"`
	RetentionDays  int           `json:"retention_days"`
	MaxStorageGB   float64       `json:"max_storage_gb"`
	ExcludedApps   []string      `json:"excluded_apps"`
	ExcludedTitles []string      `json:"excluded_titles"`
	LogLevel       string        `json:"log_level"`
}

// Default returns privacy-first default configuration.
func Default() Config {
	workers := max(1, runtime.NumCPU()/2)
	return Config{
		Addr:           "127.0.0.1:7474",
		DataDir:        defaultDataDir(),
		ConfigPath:     defaultConfigPath(),
		Interval:       5 * time.Second,
		IntervalSec:    5,
		PHashThreshold: 8,
		OCRWorkers:     workers,
		OCRLang:        "eng",
		Display:        0,
		ThumbWidth:     480,
		ThumbQuality:   78,
		RetentionDays:  30,
		MaxStorageGB:   10,
		ExcludedApps: []string{
			"1password",
			"bitwarden",
			"keepass",
			"keepassxc",
			"lastpass",
			"dashlane",
			"protonpass",
		},
		ExcludedTitles: []string{
			"private browsing",
			"incognito",
			"inprivate",
		},
		LogLevel: "info",
	}
}

// SyncDuration keeps Interval and IntervalSec consistent.
func (c *Config) SyncDuration() {
	if c.Interval <= 0 && c.IntervalSec > 0 {
		c.Interval = time.Duration(c.IntervalSec) * time.Second
	}
	if c.Interval > 0 {
		c.IntervalSec = max(1, int(c.Interval.Round(time.Second)/time.Second))
	}
}

// Validate checks configuration values for safety and correctness.
func (c Config) validate() error {
	return c.Validate()
}

// Validate checks configuration values for safety and correctness.
func (c Config) Validate() error {
	if c.Interval < time.Second {
		return fmt.Errorf("interval %v is too short (minimum 1s)", c.Interval)
	}
	if c.PHashThreshold < 0 || c.PHashThreshold > 64 {
		return fmt.Errorf("phash_threshold %d out of range (0-64)", c.PHashThreshold)
	}
	if c.OCRWorkers < 1 || c.OCRWorkers > 64 {
		return fmt.Errorf("ocr_workers %d out of range (1-64)", c.OCRWorkers)
	}
	if c.ThumbWidth < 0 || c.ThumbWidth > 4096 {
		return fmt.Errorf("thumb_width %d out of range (0-4096)", c.ThumbWidth)
	}
	if c.ThumbQuality < 1 || c.ThumbQuality > 100 {
		return fmt.Errorf("thumb_quality %d out of range (1-100)", c.ThumbQuality)
	}
	if c.RetentionDays < 0 {
		return fmt.Errorf("retention_days must be >= 0")
	}
	if c.MaxStorageGB < 0 {
		return fmt.Errorf("max_storage_gb must be >= 0")
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("unknown log level %q", c.LogLevel)
	}
	return nil
}

// LoadFile overlays values from a TOML config file onto base. Missing files are ignored.
func LoadFile(path string, base Config) (Config, error) {
	cfg := base
	cfg.ConfigPath = path

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("open config %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := stripComment(strings.TrimSpace(scanner.Text()))
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			return Config{}, fmt.Errorf("config line %d: expected key = value", lineNo)
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])

		if err := applyKV(&cfg, key, val); err != nil {
			return Config{}, fmt.Errorf("config line %d (%s): %w", lineNo, key, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	cfg.SyncDuration()
	return cfg, nil
}

// SaveFile writes cfg as clean, readable TOML to path.
func SaveFile(path string, cfg Config) error {
	cfg.SyncDuration()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	var b strings.Builder
	b.WriteString("# Rewind configuration (local-only, zero telemetry)\n\n")
	fmt.Fprintf(&b, "addr = %s\n", strconv.Quote(cfg.Addr))
	fmt.Fprintf(&b, "data_dir = %s\n", strconv.Quote(cfg.DataDir))
	fmt.Fprintf(&b, "interval = %s\n", strconv.Quote(cfg.Interval.String()))
	fmt.Fprintf(&b, "phash_threshold = %d\n", cfg.PHashThreshold)
	fmt.Fprintf(&b, "ocr_workers = %d\n", cfg.OCRWorkers)
	fmt.Fprintf(&b, "ocr_lang = %s\n", strconv.Quote(cfg.OCRLang))
	fmt.Fprintf(&b, "display = %d\n", cfg.Display)
	fmt.Fprintf(&b, "thumb_width = %d\n", cfg.ThumbWidth)
	fmt.Fprintf(&b, "thumb_quality = %d\n", cfg.ThumbQuality)
	fmt.Fprintf(&b, "retention_days = %d\n", cfg.RetentionDays)
	fmt.Fprintf(&b, "max_storage_gb = %g\n", cfg.MaxStorageGB)
	fmt.Fprintf(&b, "excluded_apps = %s\n", formatStringArray(cfg.ExcludedApps))
	fmt.Fprintf(&b, "excluded_titles = %s\n", formatStringArray(cfg.ExcludedTitles))
	fmt.Fprintf(&b, "log_level = %s\n", strconv.Quote(cfg.LogLevel))

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename config: %w", err)
	}
	return nil
}

// MaxStorageBytes returns the configured storage cap in bytes (0 means unlimited).
func (c Config) MaxStorageBytes() int64 {
	if c.MaxStorageGB <= 0 {
		return 0
	}
	return int64(c.MaxStorageGB * 1024 * 1024 * 1024)
}

func applyKV(cfg *Config, key, val string) error {
	switch key {
	case "addr":
		s, err := parseString(val)
		if err != nil {
			return err
		}
		cfg.Addr = s
	case "data_dir":
		s, err := parseString(val)
		if err != nil {
			return err
		}
		cfg.DataDir = s
	case "interval":
		s, err := parseString(val)
		if err != nil {
			return err
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		cfg.Interval = d
	case "phash_threshold":
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		cfg.PHashThreshold = n
	case "ocr_workers":
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		cfg.OCRWorkers = n
	case "ocr_lang":
		s, err := parseString(val)
		if err != nil {
			return err
		}
		cfg.OCRLang = s
	case "display":
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		cfg.Display = n
	case "thumb_width":
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		cfg.ThumbWidth = n
	case "thumb_quality":
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		cfg.ThumbQuality = n
	case "retention_days":
		n, err := strconv.Atoi(val)
		if err != nil {
			return err
		}
		cfg.RetentionDays = n
	case "max_storage_gb":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return err
		}
		cfg.MaxStorageGB = f
	case "excluded_apps":
		arr, err := parseStringArray(val)
		if err != nil {
			return err
		}
		cfg.ExcludedApps = arr
	case "excluded_titles":
		arr, err := parseStringArray(val)
		if err != nil {
			return err
		}
		cfg.ExcludedTitles = arr
	case "log_level":
		s, err := parseString(val)
		if err != nil {
			return err
		}
		cfg.LogLevel = s
	}
	return nil
}

func stripComment(line string) string {
	inQuotes := false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inQuotes {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuotes = !inQuotes
			continue
		}
		if ch == '#' && !inQuotes {
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

func parseString(val string) (string, error) {
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		return strconv.Unquote(val)
	}
	if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
		return val[1 : len(val)-1], nil
	}
	return "", fmt.Errorf("expected quoted string, got %q", val)
}

func parseStringArray(val string) ([]string, error) {
	val = strings.TrimSpace(val)
	if !strings.HasPrefix(val, "[") || !strings.HasSuffix(val, "]") {
		return nil, fmt.Errorf("expected array, got %q", val)
	}
	inner := strings.TrimSpace(val[1 : len(val)-1])
	if inner == "" {
		return []string{}, nil
	}
	parts := strings.Split(inner, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		s, err := parseString(p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func formatStringArray(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = strconv.Quote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func defaultDataDir() string {
	if base := os.Getenv("XDG_DATA_HOME"); base != "" {
		return filepath.Join(base, "rewind")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".rewind"
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "rewind")
	}
	return filepath.Join(home, ".local", "share", "rewind")
}

func defaultConfigPath() string {
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "rewind", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "config.toml"
	}
	return filepath.Join(home, ".config", "rewind", "config.toml")
}
