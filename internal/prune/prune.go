package prune

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rudnibh/rewind/internal/store"
)

// RetentionFunc returns current retentionDays and maxStorageBytes policy.
type RetentionFunc func() (retentionDays int, maxStorageBytes int64)

// Service periodically flushes the encrypted index snapshot and prunes expired frames.
type Service struct {
	store         store.Store
	logger        *slog.Logger
	flushInterval time.Duration
	pruneInterval time.Duration
	policy        RetentionFunc
}

// New creates a retention and snapshot-flush background service.
func New(s store.Store, logger *slog.Logger, policy RetentionFunc) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:         s,
		logger:        logger,
		flushInterval: 30 * time.Second,
		pruneInterval: 30 * time.Minute,
		policy:        policy,
	}
}

// Run blocks until ctx is canceled.
func (p *Service) Run(ctx context.Context) {
	flushTicker := time.NewTicker(p.flushInterval)
	defer flushTicker.Stop()

	pruneTicker := time.NewTicker(p.pruneInterval)
	defer pruneTicker.Stop()

	var mu sync.Mutex
	runPrune := func() {
		if p.policy == nil {
			return
		}
		if !mu.TryLock() {
			return
		}
		defer mu.Unlock()

		days, maxBytes := p.policy()
		if days <= 0 && maxBytes <= 0 {
			return
		}
		removed, err := p.store.Prune(days, maxBytes)
		if err != nil {
			p.logger.Error("retention prune failed", "err", err)
			return
		}
		if removed > 0 {
			p.logger.Info("retention prune completed", "removed", removed, "retentionDays", days)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-flushTicker.C:
			if err := p.store.Flush(); err != nil {
				p.logger.Error("index flush failed", "err", err)
			}
		case <-pruneTicker.C:
			runPrune()
		}
	}
}
