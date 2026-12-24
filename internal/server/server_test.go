package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rudnibh/rewind/internal/capture"
	"github.com/rudnibh/rewind/internal/config"
	"github.com/rudnibh/rewind/internal/store"
)

type fakeController struct{ paused bool }

func (f *fakeController) Pause()  { f.paused = true }
func (f *fakeController) Resume() { f.paused = false }
func (f *fakeController) IsPaused() bool {
	return f.paused
}
func (f *fakeController) Metrics() capture.Metrics {
	return capture.Metrics{Paused: f.paused, Captured: 5, SkippedDiff: 5, DedupRatio: 50, Provider: "fake"}
}

type fakeSettings struct{ cfg config.Config }

func (f *fakeSettings) Get() config.Config { return f.cfg }
func (f *fakeSettings) Update(next config.Config) (config.Config, error) {
	if err := next.Validate(); err != nil {
		return config.Config{}, err
	}
	f.cfg = next
	return next, nil
}

func newTestServer(t *testing.T) (*Server, store.Store, *fakeController) {
	t.Helper()
	dir := t.TempDir()
	enc, err := store.NewEncryptor(dir, "test-pass")
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	s, err := store.NewDiskStore(dir, enc)
	if err != nil {
		t.Fatalf("NewDiskStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctrl := &fakeController{}
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.ConfigPath = ""

	srv := New(Options{
		Store:    s,
		Capture:  ctrl,
		Settings: &fakeSettings{cfg: cfg},
		Addr:     "127.0.0.1:7474",
		Version:  "test",
	})
	return srv, s, ctrl
}

func TestServerAPIEndToEnd(t *testing.T) {
	srv, s, _ := newTestServer(t)
	h := srv.Handler()

	// Seed frame.
	f := store.Frame{
		ID:          "frame-100",
		Timestamp:   time.Now(),
		Text:        "hello modern pastel world",
		AppName:     "Firefox",
		WindowTitle: "Rewind UI",
	}
	jpegMagic := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00}
	if err := s.SaveFrame(f, []byte("png-bytes"), jpegMagic); err != nil {
		t.Fatalf("SaveFrame: %v", err)
	}

	// 1. Search returns highlighted match + security headers.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7474/api/search?q=pastel", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Error("expected Cache-Control: no-store on API response")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("expected CSP header")
	}
	var sr store.SearchResult
	if err := json.NewDecoder(rec.Body).Decode(&sr); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	if sr.Total != 1 || sr.Hits[0].Frame.ID != f.ID {
		t.Fatalf("unexpected search payload: %+v", sr)
	}

	// 2. Frame lookup by ID works (regression test for old Search(id) bug).
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7474/api/frames/"+f.ID+"/image?thumb=1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("frame thumb status = %d", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("expected image/jpeg, got %q", rec.Header().Get("Content-Type"))
	}
	if !bytes.Equal(rec.Body.Bytes(), jpegMagic) {
		t.Errorf("thumb bytes mismatch")
	}

	// 3. Timeline returns lowercase JSON without leaking ImagePath.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7474/api/timeline", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "ImagePath") {
		t.Fatalf("timeline invalid: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Pause & Resume.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7474/api/capture/pause", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "true") {
		t.Fatalf("pause failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Embedded index.html serves cleanly.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7474/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Rewind") {
		t.Fatalf("index serve failed: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "fonts.googleapis.com") {
		t.Fatal("index.html must not reference external Google Fonts CDN")
	}

	// 6. Delete frame.
	req = httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:7474/api/frames/"+f.ID, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7474/api/frames/"+f.ID, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", rec.Code)
	}
}

func TestSecurityGuards(t *testing.T) {
	srv, _, _ := newTestServer(t)
	h := srv.Handler()

	// DNS rebinding Host rejected.
	req := httptest.NewRequest(http.MethodGet, "http://evil.example.com/api/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for non-loopback Host, got %d", rec.Code)
	}

	// Cross-origin POST rejected.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7474/api/capture/pause", nil)
	req.Header.Set("Origin", "https://attacker.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for cross-origin POST, got %d", rec.Code)
	}

	// Cross-site fetch rejected.
	req = httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:7474/api/frames/foo", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for cross-site DELETE, got %d", rec.Code)
	}
}
