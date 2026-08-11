package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blevesearch/bleve/v2"
)

type Frame struct {
	ID        string
	Timestamp time.Time
	Text      string
	ImagePath string
}

type Store interface {
	SaveFrame(f Frame, imageData []byte) error
	LoadFrameImage(f Frame) ([]byte, error)
	Search(query string, limit int) ([]Frame, error)
	Close() error
}

type DiskStore struct {
	dataDir   string
	enc       *Encryptor
	index     bleve.Index
}

func NewDiskStore(dataDir string, enc *Encryptor) (*DiskStore, error) {
	indexPath := filepath.Join(dataDir, "index")

	index, err := bleve.Open(indexPath)
	if err == bleve.ErrorIndexPathDoesNotExist {
		mapping := bleve.NewIndexMapping()
		index, err = bleve.New(indexPath, mapping)
	}
	if err != nil {
		return nil, fmt.Errorf("open index: %w", err)
	}

	return &DiskStore{
		dataDir: dataDir,
		enc:     enc,
		index:   index,
	}, nil
}

func (s *DiskStore) SaveFrame(f Frame, imageData []byte) error {
	dir := filepath.Join(s.dataDir, "frames", f.Timestamp.Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	encImage, err := s.enc.Encrypt(imageData)
	if err != nil {
		return fmt.Errorf("encrypt image: %w", err)
	}

	imgPath := filepath.Join(dir, f.ID+".png.enc")
	if err := os.WriteFile(imgPath, encImage, 0600); err != nil {
		return fmt.Errorf("write image: %w", err)
	}

	encText, err := s.enc.Encrypt([]byte(f.Text))
	if err != nil {
		return fmt.Errorf("encrypt text: %w", err)
	}

	txtPath := filepath.Join(dir, f.ID+".txt.enc")
	if err := os.WriteFile(txtPath, encText, 0600); err != nil {
		return fmt.Errorf("write text: %w", err)
	}

	doc := struct {
		Text      string    `json:"text"`
		Timestamp time.Time `json:"timestamp"`
		ImagePath string    `json:"image_path"`
	}{
		Text:      f.Text,
		Timestamp: f.Timestamp,
		ImagePath: imgPath,
	}

	return s.index.Index(f.ID, doc)
}

func (s *DiskStore) Search(query string, limit int) ([]Frame, error) {
	q := bleve.NewMatchQuery(query)
	req := bleve.NewSearchRequestOptions(q, limit, 0, false)
	req.Fields = []string{"text", "timestamp", "image_path"}

	result, err := s.index.Search(req)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}

	frames := make([]Frame, 0, len(result.Hits))
	for _, hit := range result.Hits {
		f := Frame{ID: hit.ID}

		if v, ok := hit.Fields["text"].(string); ok {
			f.Text = v
		}
		if v, ok := hit.Fields["image_path"].(string); ok {
			f.ImagePath = v
		}
		if v, ok := hit.Fields["timestamp"].(string); ok {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err == nil {
				f.Timestamp = t
			}
		}

		frames = append(frames, f)
	}

	return frames, nil
}

func (s *DiskStore) LoadFrameImage(f Frame) ([]byte, error) {
	dir := filepath.Join(s.dataDir, "frames", f.Timestamp.Format("2006/01/02"))
	path := filepath.Join(dir, f.ID+".png.enc")

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	return s.enc.Decrypt(raw)
}

func (s *DiskStore) Close() error {
	return s.index.Close()
}

func IDFromPath(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(strings.TrimSuffix(base, ".txt"), ".png")
}
