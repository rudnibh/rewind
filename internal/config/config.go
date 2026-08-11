package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)


type Config struct {
	Interval time.Duration
	DataDir  string
	LogLevel string
}


func FromFlags() (Config, error) {
	interval := flag.Duration("interval", 5*time.Second, "how often to capture the screen")
	dataDir := flag.String("data-dir", defaultDataDir(), "directory to store frames and index")
	logLevel := flag.String("log-level", "info", "log verbosity: debug, info, warn, error")

	flag.Parse()

	cfg := Config{
		Interval: *interval,
		DataDir:  *dataDir,
		LogLevel: *logLevel,
	}

	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}

	return cfg, nil
}

func (c Config) validate() error {
	if c.Interval < time.Second {
		return fmt.Errorf("interval %v is too short (minimum 1s)", c.Interval)
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("unknown log level %q", c.LogLevel)
	}
	return nil
}

func defaultDataDir() string {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(os.Getenv("HOME"), ".local", "share")
	}
	return filepath.Join(base, "rewind")
}
