package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCanaryRejectsWrongPassphrase(t *testing.T) {
	dir := t.TempDir()
	enc, err := NewEncryptor(dir, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("init encryptor: %v", err)
	}
	enc.Zero()

	_, err = NewEncryptor(dir, "wrong-passphrase")
	if !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase, got %v", err)
	}
}

func TestDiskStoreLifecycleAndEncryptedSnapshot(t *testing.T) {
	dir := t.TempDir()
	enc, err := NewEncryptor(dir, "vault-pass")
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	s, err := NewDiskStore(dir, enc)
	if err != nil {
		t.Fatalf("NewDiskStore: %v", err)
	}

	now := time.Now().Truncate(time.Second)
	f1 := Frame{
		ID:          "1001-aa",
		Timestamp:   now.Add(-2 * time.Hour),
		Text:        "Designing a modern pastel UI with <script>alert(1)</script> safety",
		AppName:     "Code",
		WindowTitle: "styles.css - rewind",
		Width:       1920,
		Height:      1080,
	}
	f2 := Frame{
		ID:          "1002-bb",
		Timestamp:   now.Add(-10 * time.Minute),
		Text:        "Reading Go concurrency documentation on worker pools",
		AppName:     "Firefox",
		WindowTitle: "Go Docs",
		Width:       1920,
		Height:      1080,
	}

	if err := s.SaveFrame(f1, []byte("fake-png-1"), []byte("fake-jpg-1")); err != nil {
		t.Fatalf("SaveFrame f1: %v", err)
	}
	if err := s.SaveFrame(f2, []byte("fake-png-2"), []byte("fake-jpg-2")); err != nil {
		t.Fatalf("SaveFrame f2: %v", err)
	}

	// Verify exact lookup by ID.
	got, err := s.GetFrame(f1.ID)
	if err != nil {
		t.Fatalf("GetFrame: %v", err)
	}
	if got.AppName != "Code" {
		t.Errorf("got app %q, want Code", got.AppName)
	}

	// Verify path traversal is rejected.
	if _, err := s.GetFrame("../store.salt"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("expected ErrInvalidID for traversal, got %v", err)
	}

	// Verify image & thumbnail roundtrip.
	img, err := s.LoadFrameImage(got)
	if err != nil || !bytes.Equal(img, []byte("fake-png-1")) {
		t.Fatalf("LoadFrameImage mismatch: err=%v got=%q", err, img)
	}
	thumb, err := s.LoadFrameThumb(got)
	if err != nil || !bytes.Equal(thumb, []byte("fake-jpg-1")) {
		t.Fatalf("LoadFrameThumb mismatch: err=%v got=%q", err, thumb)
	}

	// Search highlights safely escape HTML.
	sr, err := s.Search(SearchQuery{Query: "pastel", Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if sr.Total != 1 || sr.Hits[0].Frame.ID != f1.ID {
		t.Fatalf("unexpected search results: %+v", sr)
	}
	hl := sr.Hits[0].Highlight
	if !strings.Contains(hl, "<mark>pastel</mark>") {
		t.Errorf("expected highlight mark, got %q", hl)
	}
	if strings.Contains(hl, "<script>") {
		t.Errorf("XSS tag leaked unescaped into highlight: %q", hl)
	}

	// App filter + timeline order (newest first).
	page, err := s.Timeline(TimelineQuery{Limit: 10})
	if err != nil {
		t.Fatalf("Timeline: %v", err)
	}
	if page.Total != 2 || page.Frames[0].ID != f2.ID {
		t.Fatalf("expected newest frame first, got %+v", page.Frames)
	}

	// Flush & verify snapshot on disk is encrypted (contains no plaintext OCR text).
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	rawSnap, err := os.ReadFile(filepath.Join(dir, indexSnapshotFile))
	if err != nil {
		t.Fatalf("read index.enc: %v", err)
	}
	if bytes.Contains(rawSnap, []byte("concurrency")) || bytes.Contains(rawSnap, []byte("pastel")) {
		t.Fatal("index.enc leaked plaintext OCR text!")
	}

	// Reopen and confirm full index restored.
	s2, err := NewDiskStore(dir, enc)
	if err != nil {
		t.Fatalf("reopen NewDiskStore: %v", err)
	}
	defer s2.Close()

	sr2, err := s2.Search(SearchQuery{Query: "concurrency", Limit: 10})
	if err != nil || sr2.Total != 1 {
		t.Fatalf("expected 1 hit after reopen, err=%v got=%d", err, sr2.Total)
	}

	// Stats check.
	st, err := s2.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.TotalFrames != 2 || len(st.TopApps) != 2 {
		t.Errorf("unexpected stats: %+v", st)
	}

	// Prune old frame.
	removed, err := s2.Prune(0, 1) // quota forces removal of all frames
	if err != nil || removed != 2 {
		t.Fatalf("Prune: removed=%d err=%v", removed, err)
	}
}

func TestMakeSnippetRuneSafe(t *testing.T) {
	text := strings.Repeat("こんにちは世界 ", 40) + "needle here"
	snip := makeSnippet(text, []string{"needle"}, 40)
	if !strings.Contains(snip, "needle") {
		t.Errorf("snippet missing needle: %q", snip)
	}
}
