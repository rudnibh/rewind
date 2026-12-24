package store

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// RekeyStats reports counts from a vault passphrase rotation.
type RekeyStats struct {
	FilesRekeyed int
	Frames       int
}

// ReindexStats reports counts from rebuilding index.enc from encrypted blobs on disk.
type ReindexStats struct {
	FramesIndexed int
	Skipped       int
	PreservedMeta int
}

// ExportOptions configures decrypting frames from the vault to a directory.
type ExportOptions struct {
	OutDir   string
	ID       string
	Query    string
	From     time.Time
	To       time.Time
	WithText bool
	Manifest bool
}

// ExportResult reports exported frame counts.
type ExportResult struct {
	Exported int
	OutDir   string
}

// newEncryptorWithNewSalt creates a fresh Encryptor with a brand new random salt
// and writes store.salt + store.check into dir.
func newEncryptorWithNewSalt(dir, passphrase string) (*Encryptor, error) {
	if passphrase == "" {
		return nil, errors.New("new passphrase must not be empty")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}
	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, saltFile), salt, 0600); err != nil {
		return nil, fmt.Errorf("write salt: %w", err)
	}

	raw := argon2.IDKey([]byte(passphrase), salt, 1, 64*1024, 4, keyLen)
	var key [keyLen]byte
	copy(key[:], raw)
	clear(raw)

	enc := &Encryptor{key: key}
	if err := enc.verifyOrCreateCanary(dir); err != nil {
		enc.Zero()
		return nil, err
	}
	return enc, nil
}

// RekeyVault rotates the vault passphrase safely by re-encrypting every encrypted
// file into a sibling staging directory, verifying the new vault, and swapping atomically.
func RekeyVault(dataDir, oldPass, newPass string) (RekeyStats, error) {
	var stats RekeyStats
	cleanDir := filepath.Clean(dataDir)
	if newPass == "" {
		return stats, errors.New("new passphrase must not be empty")
	}
	if newPass == oldPass {
		return stats, errors.New("new passphrase matches current passphrase")
	}

	oldEnc, err := NewEncryptor(cleanDir, oldPass)
	if err != nil {
		return stats, fmt.Errorf("unlock vault: %w", err)
	}
	defer oldEnc.Zero()

	suffix, err := randomHex(4)
	if err != nil {
		return stats, err
	}
	stageDir := cleanDir + ".rekey-tmp-" + suffix
	backupDir := cleanDir + ".rekey-old-" + suffix

	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	newEnc, err := newEncryptorWithNewSalt(stageDir, newPass)
	if err != nil {
		return stats, fmt.Errorf("init new key: %w", err)
	}
	defer newEnc.Zero()

	// Re-encrypt index.enc if present.
	oldIndexPath := filepath.Join(cleanDir, indexSnapshotFile)
	if rawIdx, err := os.ReadFile(oldIndexPath); err == nil {
		plain, decErr := oldEnc.Decrypt(rawIdx)
		if decErr != nil {
			return stats, fmt.Errorf("decrypt %s: %w", indexSnapshotFile, decErr)
		}
		if payload, pErr := decodeSnapshotBytes(plain); pErr == nil {
			stats.Frames = len(payload.Frames)
		}
		sealed, encErr := newEnc.Encrypt(plain)
		if encErr != nil {
			return stats, fmt.Errorf("re-encrypt %s: %w", indexSnapshotFile, encErr)
		}
		if wErr := writeFileAtomic(filepath.Join(stageDir, indexSnapshotFile), sealed, 0600); wErr != nil {
			return stats, fmt.Errorf("write %s: %w", indexSnapshotFile, wErr)
		}
		stats.FilesRekeyed++
	} else if !errors.Is(err, os.ErrNotExist) {
		return stats, fmt.Errorf("read %s: %w", indexSnapshotFile, err)
	}

	// Re-encrypt all frame blobs (*.enc) under frames/.
	oldFramesDir := filepath.Join(cleanDir, "frames")
	newFramesDir := filepath.Join(stageDir, "frames")
	if err := os.MkdirAll(newFramesDir, 0700); err != nil {
		return stats, fmt.Errorf("create frames staging dir: %w", err)
	}

	if _, err := os.Stat(oldFramesDir); err == nil {
		walkErr := filepath.WalkDir(oldFramesDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(oldFramesDir, path)
			if err != nil {
				return err
			}
			dst := filepath.Join(newFramesDir, rel)
			if d.IsDir() {
				return os.MkdirAll(dst, 0700)
			}
			if !strings.HasSuffix(d.Name(), ".enc") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read %s: %w", rel, err)
			}
			plain, err := oldEnc.Decrypt(raw)
			if err != nil {
				return fmt.Errorf("decrypt %s: %w", rel, err)
			}
			sealed, err := newEnc.Encrypt(plain)
			if err != nil {
				return fmt.Errorf("re-encrypt %s: %w", rel, err)
			}
			if err := writeFileAtomic(dst, sealed, 0600); err != nil {
				return fmt.Errorf("write %s: %w", rel, err)
			}
			stats.FilesRekeyed++
			return nil
		})
		if walkErr != nil {
			return stats, walkErr
		}
	}

	// Verify the staged vault unlocks cleanly with the new passphrase before swapping.
	verifyEnc, err := NewEncryptor(stageDir, newPass)
	if err != nil {
		return stats, fmt.Errorf("verify rekeyed vault: %w", err)
	}
	verifyEnc.Zero()

	if err := os.Rename(cleanDir, backupDir); err != nil {
		return stats, fmt.Errorf("backup old vault: %w", err)
	}
	if err := os.Rename(stageDir, cleanDir); err != nil {
		// Restore original vault on swap failure.
		_ = os.Rename(backupDir, cleanDir)
		return stats, fmt.Errorf("swap new vault into place: %w", err)
	}
	cleanupStage = false
	_ = os.RemoveAll(backupDir)

	return stats, nil
}

// ReindexVault rebuilds index.enc from encrypted frame blobs on disk, preserving
// existing metadata (app name, window title, dimensions) when the previous snapshot is readable.
func ReindexVault(dataDir string, enc *Encryptor) (ReindexStats, error) {
	var stats ReindexStats

	// Load existing snapshot metadata best-effort (do not fail if index.enc is missing/corrupt).
	existingMeta := make(map[string]Frame)
	if rawIdx, err := os.ReadFile(filepath.Join(dataDir, indexSnapshotFile)); err == nil {
		if plain, decErr := enc.Decrypt(rawIdx); decErr == nil {
			if payload, pErr := decodeSnapshotBytes(plain); pErr == nil {
				for _, f := range payload.Frames {
					existingMeta[f.ID] = f
				}
			}
		}
	}

	framesRoot := filepath.Join(dataDir, "frames")
	if _, err := os.Stat(framesRoot); errors.Is(err, os.ErrNotExist) {
		return stats, nil
	}

	rebuilt := make(map[string]Frame)
	err := filepath.WalkDir(framesRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(d.Name(), ".txt.enc") && !strings.HasSuffix(d.Name(), ".png.enc") {
			return nil
		}
		id := IDFromPath(path)
		if ValidateID(id) != nil {
			stats.Skipped++
			return nil
		}

		f := rebuilt[id]
		if f.ID == "" {
			if prev, ok := existingMeta[id]; ok {
				f = prev
				stats.PreservedMeta++
			}
			f.ID = id
		}

		info, statErr := d.Info()
		if f.Timestamp.IsZero() {
			f.Timestamp = inferTimestamp(id, path, info)
		}

		switch {
		case strings.HasSuffix(d.Name(), ".png.enc"):
			if statErr == nil {
				f.SizeBytes = info.Size()
			}
			thumbPath := strings.TrimSuffix(path, ".png.enc") + ".thumb.enc"
			if tInfo, tErr := os.Stat(thumbPath); tErr == nil {
				f.ThumbBytes = tInfo.Size()
			}
			f.ImagePath = path
		case strings.HasSuffix(d.Name(), ".txt.enc"):
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				stats.Skipped++
				return nil
			}
			plain, decErr := enc.Decrypt(raw)
			if decErr != nil {
				stats.Skipped++
				return nil
			}
			f.Text = string(plain)
		}

		rebuilt[id] = f
		return nil
	})
	if err != nil {
		return stats, fmt.Errorf("walk frames: %w", err)
	}

	frames := make([]Frame, 0, len(rebuilt))
	for _, f := range rebuilt {
		frames = append(frames, f)
	}
	sort.Slice(frames, func(i, j int) bool {
		return frames[i].Timestamp.Before(frames[j].Timestamp)
	})

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if err := json.NewEncoder(gw).Encode(snapshotPayload{Version: 1, Frames: frames}); err != nil {
		_ = gw.Close()
		return stats, fmt.Errorf("encode snapshot: %w", err)
	}
	if err := gw.Close(); err != nil {
		return stats, fmt.Errorf("close gzip snapshot: %w", err)
	}
	sealed, err := enc.Encrypt(gzBuf.Bytes())
	if err != nil {
		return stats, fmt.Errorf("encrypt snapshot: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dataDir, indexSnapshotFile), sealed, 0600); err != nil {
		return stats, fmt.Errorf("write snapshot: %w", err)
	}

	stats.FramesIndexed = len(frames)
	return stats, nil
}

// ExportFrames decrypts matching frames to opts.OutDir with strict 0700/0600 permissions.
func (s *DiskStore) ExportFrames(opts ExportOptions) (ExportResult, error) {
	if opts.OutDir == "" {
		return ExportResult{}, errors.New("output directory is required")
	}
	if err := os.MkdirAll(opts.OutDir, 0700); err != nil {
		return ExportResult{}, fmt.Errorf("create output dir: %w", err)
	}

	var targets []Frame
	switch {
	case opts.ID != "":
		f, err := s.GetFrame(opts.ID)
		if err != nil {
			return ExportResult{}, err
		}
		targets = []Frame{f}
	case opts.Query != "":
		res, err := s.Search(SearchQuery{
			Query: opts.Query,
			From:  opts.From,
			To:    opts.To,
			Limit: maxLimit,
		})
		if err != nil {
			return ExportResult{}, err
		}
		targets = make([]Frame, 0, len(res.Hits))
		for _, h := range res.Hits {
			targets = append(targets, h.Frame)
		}
	default:
		page, err := s.Timeline(TimelineQuery{
			From:  opts.From,
			To:    opts.To,
			Limit: maxLimit,
		})
		if err != nil {
			return ExportResult{}, err
		}
		targets = page.Frames
	}

	manifest := make([]Frame, 0, len(targets))
	exported := 0
	for _, f := range targets {
		img, err := s.LoadFrameImage(f)
		if err != nil {
			return ExportResult{Exported: exported, OutDir: opts.OutDir}, fmt.Errorf("load image %s: %w", f.ID, err)
		}
		if err := writeFileAtomic(filepath.Join(opts.OutDir, f.ID+".png"), img, 0600); err != nil {
			return ExportResult{Exported: exported, OutDir: opts.OutDir}, fmt.Errorf("write %s.png: %w", f.ID, err)
		}
		if opts.WithText {
			if err := writeFileAtomic(filepath.Join(opts.OutDir, f.ID+".txt"), []byte(f.Text), 0600); err != nil {
				return ExportResult{Exported: exported, OutDir: opts.OutDir}, fmt.Errorf("write %s.txt: %w", f.ID, err)
			}
		}
		manifest = append(manifest, f)
		exported++
	}

	if opts.Manifest {
		data, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return ExportResult{Exported: exported, OutDir: opts.OutDir}, fmt.Errorf("marshal manifest: %w", err)
		}
		if err := writeFileAtomic(filepath.Join(opts.OutDir, "manifest.json"), data, 0600); err != nil {
			return ExportResult{Exported: exported, OutDir: opts.OutDir}, fmt.Errorf("write manifest: %w", err)
		}
	}

	return ExportResult{Exported: exported, OutDir: opts.OutDir}, nil
}

func decodeSnapshotBytes(plain []byte) (snapshotPayload, error) {
	gr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return snapshotPayload{}, err
	}
	defer gr.Close()
	data, err := io.ReadAll(gr)
	if err != nil {
		return snapshotPayload{}, err
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return snapshotPayload{}, err
	}
	return payload, nil
}

func inferTimestamp(id, path string, info fs.FileInfo) time.Time {
	// Parse date folder frames/YYYY/MM/DD/ first so s.frameDir(f.Timestamp)
	// always resolves back to the directory holding the encrypted blobs.
	var folderDate time.Time
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i := len(parts) - 4; i >= 0; i-- {
		if parts[i] == "frames" && i+3 < len(parts) {
			if t, err := time.Parse("2006/01/02", parts[i+1]+"/"+parts[i+2]+"/"+parts[i+3]); err == nil {
				folderDate = t.UTC()
			}
			break
		}
	}

	// New IDs begin with "<unixMilli>-<hex>".
	var idTime time.Time
	head := id
	if idx := strings.IndexByte(id, '-'); idx > 0 {
		head = id[:idx]
	}
	if n, err := strconv.ParseInt(head, 10, 64); err == nil {
		if n > 1_000_000_000_000 {
			idTime = time.UnixMilli(n).UTC()
		} else if n > 1_000_000_000 {
			idTime = time.Unix(n, 0).UTC()
		}
	}

	if !folderDate.IsZero() {
		if !idTime.IsZero() {
			if idTime.Format("2006-01-02") == folderDate.Format("2006-01-02") {
				return idTime
			}
			// Preserve time-of-day from ID while keeping the actual folder date.
			return time.Date(
				folderDate.Year(), folderDate.Month(), folderDate.Day(),
				idTime.Hour(), idTime.Minute(), idTime.Second(), idTime.Nanosecond(),
				time.UTC,
			)
		}
		if info != nil {
			m := info.ModTime().UTC()
			return time.Date(
				folderDate.Year(), folderDate.Month(), folderDate.Day(),
				m.Hour(), m.Minute(), m.Second(), m.Nanosecond(),
				time.UTC,
			)
		}
		return folderDate
	}

	if !idTime.IsZero() {
		return idTime
	}
	if info != nil {
		return info.ModTime()
	}
	return time.Now()
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
