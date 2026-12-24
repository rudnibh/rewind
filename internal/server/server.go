package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rudnibh/rewind/internal/capture"
	"github.com/rudnibh/rewind/internal/config"
	"github.com/rudnibh/rewind/internal/store"
)

// CaptureController abstracts live capture controls exposed via the API.
type CaptureController interface {
	Pause()
	Resume()
	IsPaused() bool
	Metrics() capture.Metrics
}

// SettingsProvider persists and applies runtime config updates.
type SettingsProvider interface {
	Get() config.Config
	Update(patch config.Config) (config.Config, error)
}

// Options configures the local HTTP server.
type Options struct {
	Store    store.Store
	Capture  CaptureController
	Settings SettingsProvider
	Addr     string
	Version  string
	Logger   *slog.Logger
}

// Server serves the embedded pastel web UI and hardened local REST API.
type Server struct {
	store     store.Store
	capture   CaptureController
	settings  SettingsProvider
	logger    *slog.Logger
	addr      string
	version   string
	startedAt time.Time
	mu        sync.RWMutex
	handler   http.Handler
}

// New constructs a Server from options.
func New(opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	s := &Server{
		store:     opts.Store,
		capture:   opts.Capture,
		settings:  opts.Settings,
		addr:      opts.Addr,
		version:   opts.Version,
		logger:    opts.Logger,
		startedAt: time.Now(),
	}
	s.handler = s.buildHandler()
	return s
}

// Handler returns the configured HTTP handler (useful for httptest).
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// Modern REST API routes
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/timeline", s.handleTimeline)
	mux.HandleFunc("GET /api/frames/{id}", s.handleGetFrame)
	mux.HandleFunc("GET /api/frames/{id}/image", s.handleFrameImage)
	mux.HandleFunc("DELETE /api/frames/{id}", s.handleDeleteFrame)
	mux.HandleFunc("POST /api/capture/pause", s.handlePause)
	mux.HandleFunc("POST /api/capture/resume", s.handleResume)
	mux.HandleFunc("GET /api/stats", s.handleStats)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PATCH /api/settings", s.handleUpdateSettings)
	mux.HandleFunc("POST /api/prune", s.handlePrune)

	// Compatibility aliases for earlier CLI/client usage
	mux.HandleFunc("GET /search", s.handleLegacySearch)
	mux.HandleFunc("GET /frame/{id}", s.handleFrameImage)
	mux.HandleFunc("GET /timeline", s.handleTimeline)

	// Embedded offline web UI
	mux.Handle("GET /", http.FileServer(http.FS(staticFiles())))

	return s.securityHeaders(s.hostGuard(s.originGuard(mux)))
}

// Run starts the HTTP server and gracefully shuts down when ctx is canceled.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("web UI available", "url", "http://"+s.addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("http server: %w", err)
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return <-errCh
	case err := <-errCh:
		return err
	}
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
		)

		p := r.URL.Path
		if strings.HasPrefix(p, "/api/") || p == "/search" || p == "/timeline" || strings.HasPrefix(p, "/frame/") {
			h.Set("Cache-Control", "no-store, max-age=0")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(strings.ToLower(host), "[]")
		if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "" {
			writeJSONError(w, http.StatusForbidden, "forbidden host")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) originGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if sfs := r.Header.Get("Sec-Fetch-Site"); sfs == "cross-site" {
				writeJSONError(w, http.StatusForbidden, "cross-site request blocked")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !isLoopbackHost(u.Hostname()) {
					writeJSONError(w, http.StatusForbidden, "cross-origin request blocked")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(h string) bool {
	h = strings.Trim(strings.ToLower(h), "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	paused := false
	var metrics capture.Metrics
	if s.capture != nil {
		metrics = s.capture.Metrics()
		paused = metrics.Paused
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        s.version,
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
		"paused":         paused,
		"capture":        metrics,
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sq := store.SearchQuery{
		Query:  q.Get("q"),
		App:    q.Get("app"),
		Sort:   q.Get("sort"),
		Limit:  parseIntParam(q.Get("limit"), 48),
		Offset: parseIntParam(q.Get("offset"), 0),
		From:   parseTimeParam(q.Get("from"), false),
		To:     parseTimeParam(q.Get("to"), true),
	}

	s.mu.RLock()
	res, err := s.store.Search(sq)
	s.mu.RUnlock()
	if err != nil {
		s.logger.Error("search failed", "query", sq.Query, "err", err)
		writeJSONError(w, http.StatusInternalServerError, "search failed")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLegacySearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSONError(w, http.StatusBadRequest, "missing query parameter 'q'")
		return
	}
	s.mu.RLock()
	res, err := s.store.Search(store.SearchQuery{Query: q, Limit: 50})
	s.mu.RUnlock()
	if err != nil {
		s.logger.Error("search failed", "query", q, "err", err)
		writeJSONError(w, http.StatusInternalServerError, "search failed")
		return
	}
	type legacyResult struct {
		ID        string    `json:"id"`
		Timestamp time.Time `json:"timestamp"`
		Snippet   string    `json:"snippet"`
		AppName   string    `json:"app_name,omitempty"`
	}
	out := make([]legacyResult, 0, len(res.Hits))
	for _, h := range res.Hits {
		out = append(out, legacyResult{
			ID:        h.Frame.ID,
			Timestamp: h.Frame.Timestamp,
			Snippet:   h.Snippet,
			AppName:   h.Frame.AppName,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tq := store.TimelineQuery{
		Day:    q.Get("day"),
		App:    q.Get("app"),
		From:   parseTimeParam(q.Get("from"), false),
		To:     parseTimeParam(q.Get("to"), true),
		Limit:  parseIntParam(q.Get("limit"), 240),
		Offset: parseIntParam(q.Get("offset"), 0),
	}

	s.mu.RLock()
	page, err := s.store.Timeline(tq)
	s.mu.RUnlock()
	if err != nil {
		s.logger.Error("timeline failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to load timeline")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetFrame(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.RLock()
	f, err := s.store.GetFrame(id)
	s.mu.RUnlock()
	if err != nil {
		s.writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleFrameImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wantThumb := r.URL.Query().Get("thumb") == "1" || r.URL.Query().Get("thumb") == "true"

	s.mu.RLock()
	f, err := s.store.GetFrame(id)
	s.mu.RUnlock()
	if err != nil {
		s.writeStoreErr(w, err)
		return
	}

	var data []byte
	contentType := "image/png"
	if wantThumb {
		data, err = s.store.LoadFrameThumb(f)
		// JPEG thumbnails start with FF D8 FF.
		if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
			contentType = "image/jpeg"
		}
	} else {
		data, err = s.store.LoadFrameImage(f)
	}
	if err != nil {
		s.logger.Error("load frame image", "id", id, "thumb", wantThumb, "err", err)
		writeJSONError(w, http.StatusNotFound, "frame image not found")
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) handleDeleteFrame(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	err := s.store.DeleteFrame(id)
	s.mu.Unlock()
	if err != nil {
		s.writeStoreErr(w, err)
		return
	}
	_ = s.store.Flush()
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handlePause(w http.ResponseWriter, _ *http.Request) {
	if s.capture != nil {
		s.capture.Pause()
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": true})
}

func (s *Server) handleResume(w http.ResponseWriter, _ *http.Request) {
	if s.capture != nil {
		s.capture.Resume()
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": false})
}

func (s *Server) handleStats(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	st, err := s.store.Stats()
	s.mu.RUnlock()
	if err != nil {
		s.logger.Error("stats failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to compute stats")
		return
	}
	var capMetrics capture.Metrics
	if s.capture != nil {
		capMetrics = s.capture.Metrics()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"store":   st,
		"capture": capMetrics,
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	if s.settings == nil {
		writeJSONError(w, http.StatusNotImplemented, "settings unavailable")
		return
	}
	cfg := s.settings.Get()
	cfg.SyncDuration()
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		writeJSONError(w, http.StatusNotImplemented, "settings unavailable")
		return
	}
	current := s.settings.Get()
	var patch config.Config = current
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&patch); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	// Preserve read-only/sensitive startup paths.
	patch.Addr = current.Addr
	patch.DataDir = current.DataDir
	patch.ConfigPath = current.ConfigPath
	if patch.IntervalSec > 0 {
		patch.Interval = time.Duration(patch.IntervalSec) * time.Second
	} else {
		patch.Interval = current.Interval
	}
	patch.SyncDuration()

	updated, err := s.settings.Update(patch)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePrune(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RetentionDays *int     `json:"retention_days"`
		MaxStorageGB  *float64 `json:"max_storage_gb"`
		From          string   `json:"from"`
		To            string   `json:"to"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	}

	if body.From != "" || body.To != "" {
		from := parseTimeParam(body.From, false)
		to := parseTimeParam(body.To, true)
		if from.IsZero() && to.IsZero() {
			writeJSONError(w, http.StatusBadRequest, "invalid date range")
			return
		}
		removed, err := s.store.DeleteRange(from, to)
		if err != nil {
			s.logger.Error("delete range failed", "err", err)
			writeJSONError(w, http.StatusInternalServerError, "delete range failed")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
		return
	}

	days := 0
	var maxBytes int64
	if s.settings != nil {
		cfg := s.settings.Get()
		days = cfg.RetentionDays
		maxBytes = cfg.MaxStorageBytes()
	}
	if body.RetentionDays != nil {
		days = *body.RetentionDays
	}
	if body.MaxStorageGB != nil {
		if *body.MaxStorageGB <= 0 {
			maxBytes = 0
		} else {
			maxBytes = int64(*body.MaxStorageGB * 1024 * 1024 * 1024)
		}
	}

	removed, err := s.store.Prune(days, maxBytes)
	if err != nil {
		s.logger.Error("prune failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "prune failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func (s *Server) writeStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidID):
		writeJSONError(w, http.StatusBadRequest, "invalid frame id")
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "frame not found")
	default:
		s.logger.Error("store error", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parseIntParam(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func parseTimeParam(raw string, endOfDay bool) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		if endOfDay {
			return t.Add(24*time.Hour - time.Nanosecond)
		}
		return t
	}
	return time.Time{}
}
