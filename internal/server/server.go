package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/rudnibh/rewind/internal/store"
)

type Server struct {
	store  store.Store
	mu     sync.RWMutex
	logger *slog.Logger
	addr   string
}

func New(s store.Store, addr string, logger *slog.Logger) *Server {
	return &Server{
		store:  s,
		addr:   addr,
		logger: logger,
	}
}

func (s *Server) Run(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", s.handleSearch)
	mux.HandleFunc("GET /frame/{id}", s.handleFrame)
	mux.HandleFunc("GET /timeline", s.handleTimeline)
	mux.Handle("GET /", http.FileServer(http.FS(staticFiles())))

	srv := &http.Server{
		Addr:         s.addr,
		Handler:      mux,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	s.logger.Info("web UI available", "url", "http://"+s.addr)

	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}

type searchResult struct {
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Snippet   string    `json:"snippet"`
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, "missing query parameter 'q'", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	frames, err := s.store.Search(q, 50)
	s.mu.RUnlock()

	if err != nil {
		s.logger.Error("search failed", "query", q, "err", err)
		http.Error(w, "search failed", http.StatusInternalServerError)
		return
	}

	results := make([]searchResult, 0, len(frames))
	for _, f := range frames {
		snippet := f.Text
		if len(snippet) > 200 {
			snippet = snippet[:200] + "…"
		}
		results = append(results, searchResult{
			ID:        f.ID,
			Timestamp: f.Timestamp,
			Snippet:   snippet,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(results)
}

func (s *Server) handleFrame(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	s.mu.RLock()
	frames, err := s.store.Search(id, 1)
	s.mu.RUnlock()

	if err != nil || len(frames) == 0 {
		http.NotFound(w, r)
		return
	}

	imgData, err := s.store.LoadFrameImage(frames[0])
	if err != nil {
		s.logger.Error("load frame image", "id", id, "err", err)
		http.Error(w, "frame not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Write(imgData)
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	frames, err := s.store.Search("*", 200)
	s.mu.RUnlock()

	if err != nil {
		http.Error(w, "failed to load timeline", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(frames)
}
