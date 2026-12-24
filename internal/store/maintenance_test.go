package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRekeyReindexAndExport(t *testing.T) {
	dir := t.TempDir()
	enc, err := NewEncryptor(dir, "old-secret-pass")
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	s, err := NewDiskStore(dir, enc)
	if err != nil {
		t.Fatalf("NewDiskStore: %v", err)
	}

	ts := time.Now().Truncate(time.Second)
	f1 := Frame{
		ID:          "1735000000001-aa11",
		Timestamp:   ts.Add(-10 * time.Minute),
		Text:        "Quarterly architecture notes for Rewind encryption",
		AppName:     "Obsidian",
		WindowTitle: "Notes",
		Width:       1280,
		Height:      720,
	}
	f2 := Frame{
		ID:          "1735000000002-bb22",
		Timestamp:   ts,
		Text:        "Deploying Wayland grim screen capture service",
		AppName:     "Terminal",
		WindowTitle: "zsh",
		Width:       1280,
		Height:      720,
	}

	if err := s.SaveFrame(f1, []byte("png-data-1"), []byte("jpg-1")); err != nil {
		t.Fatalf("SaveFrame f1: %v", err)
	}
	if err := s.SaveFrame(f2, []byte("png-data-2"), []byte("jpg-2")); err != nil {
		t.Fatalf("SaveFrame f2: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	enc.Zero()

	// 1. Rekey with wrong old passphrase must fail without touching vault.
	if _, err := RekeyVault(dir, "not-the-pass", "new-secret-pass"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase, got %v", err)
	}

	// 2. Rekey cleanly to new passphrase.
	rk, err := RekeyVault(dir, "old-secret-pass", "new-secret-pass")
	if err != nil {
		t.Fatalf("RekeyVault: %v", err)
	}
	if rk.Frames != 2 || rk.FilesRekeyed < 7 {
		t.Errorf("unexpected rekey stats: %+v", rk)
	}

	// Old passphrase must no longer unlock.
	if _, err := NewEncryptor(dir, "old-secret-pass"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("old passphrase still unlocked vault: %v", err)
	}

	// New passphrase unlocks and decrypts everything cleanly.
	newEnc, err := NewEncryptor(dir, "new-secret-pass")
	if err != nil {
		t.Fatalf("NewEncryptor new pass: %v", err)
	}
	defer newEnc.Zero()

	// 3. Delete index.enc and rebuild from encrypted blobs on disk.
	if err := os.Remove(filepath.Join(dir, indexSnapshotFile)); err != nil {
		t.Fatalf("remove index.enc: %v", err)
	}
	ri, err := ReindexVault(dir, newEnc)
	if err != nil {
		t.Fatalf("ReindexVault: %v", err)
	}
	if ri.FramesIndexed != 2 || ri.Skipped != 0 {
		t.Fatalf("unexpected reindex stats: %+v", ri)
	}

	s2, err := NewDiskStore(dir, newEnc)
	if err != nil {
		t.Fatalf("reopen DiskStore after reindex: %v", err)
	}
	defer s2.Close()

	sr, err := s2.Search(SearchQuery{Query: "Wayland", Limit: 10})
	if err != nil || sr.Total != 1 || sr.Hits[0].Frame.ID != f2.ID {
		t.Fatalf("search after reindex failed: err=%v res=%+v", err, sr)
	}

	// 4. Export matching frames with OCR sidecar and manifest.
	outDir := filepath.Join(t.TempDir(), "exported")
	exp, err := s2.ExportFrames(ExportOptions{
		OutDir:   outDir,
		Query:    "Wayland",
		WithText: true,
		Manifest: true,
	})
	if err != nil {
		t.Fatalf("ExportFrames: %v", err)
	}
	if exp.Exported != 1 {
		t.Fatalf("exported = %d, want 1", exp.Exported)
	}

	gotImg, err := os.ReadFile(filepath.Join(outDir, f2.ID+".png"))
	if err != nil || !bytes.Equal(gotImg, []byte("png-data-2")) {
		t.Fatalf("exported png mismatch: err=%v got=%q", err, gotImg)
	}
	gotTxt, err := os.ReadFile(filepath.Join(outDir, f2.ID+".txt"))
	if err != nil || string(gotTxt) != f2.Text {
		t.Fatalf("exported txt mismatch: err=%v got=%q", err, gotTxt)
	}
	rawManifest, err := os.ReadFile(filepath.Join(outDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest []Frame
	if err := json.Unmarshal(rawManifest, &manifest); err != nil || len(manifest) != 1 {
		t.Fatalf("invalid manifest: err=%v len=%d", err, len(manifest))
	}
}
