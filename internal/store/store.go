package store

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search/query"
)

const (
	indexSnapshotFile = "index.enc"
	defaultLimit      = 50
	maxLimit          = 500
)

var (
	// ErrNotFound is returned when a requested frame ID does not exist.
	ErrNotFound = errors.New("frame not found")
	// ErrInvalidID is returned when a frame ID contains disallowed characters.
	ErrInvalidID = errors.New("invalid frame id")

	validIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
)

// Frame stores metadata and extracted OCR text for a single captured screenshot.
type Frame struct {
	ID          string    `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	Text        string    `json:"text"`
	AppName     string    `json:"app_name,omitempty"`
	WindowTitle string    `json:"window_title,omitempty"`
	Width       int       `json:"width,omitempty"`
	Height      int       `json:"height,omitempty"`
	SizeBytes   int64     `json:"size_bytes,omitempty"`
	ThumbBytes  int64     `json:"thumb_bytes,omitempty"`
	OCRDuration int64     `json:"ocr_duration_ms,omitempty"`
	// ImagePath is kept for internal callers and never serialized to HTTP clients.
	ImagePath string `json:"-"`
}

// SearchQuery defines parameters for full-text search across captured frames.
type SearchQuery struct {
	Query  string
	App    string
	From   time.Time
	To     time.Time
	Sort   string // "relevance" or "newest"
	Limit  int
	Offset int
}

// SearchHit wraps a matched frame with rune-safe plain and HTML-highlighted snippets.
type SearchHit struct {
	Frame     Frame   `json:"frame"`
	Snippet   string  `json:"snippet"`
	Highlight string  `json:"highlight"`
	Score     float64 `json:"score"`
}

// SearchResult holds paginated search results plus available app facets.
type SearchResult struct {
	Hits   []SearchHit `json:"hits"`
	Total  int         `json:"total"`
	Apps   []string    `json:"apps"`
	TookMS int64       `json:"took_ms"`
}

// TimelineQuery defines parameters for chronological frame browsing.
type TimelineQuery struct {
	Day    string // Optional YYYY-MM-DD in local time.
	From   time.Time
	To     time.Time
	App    string
	Limit  int
	Offset int
}

// ActivityBucket aggregates capture density for timeline sparklines.
type ActivityBucket struct {
	Time  time.Time `json:"time"`
	Count int       `json:"count"`
}

// DaySummary lists captured frame counts per calendar day.
type DaySummary struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
}

// TimelinePage holds a page of frames along with day summaries and density buckets.
type TimelinePage struct {
	Frames  []Frame          `json:"frames"`
	Total   int              `json:"total"`
	Days    []DaySummary     `json:"days"`
	Buckets []ActivityBucket `json:"buckets"`
}

// AppStat represents capture counts for a single application.
type AppStat struct {
	App   string `json:"app"`
	Count int    `json:"count"`
}

// Stats summarizes vault usage and activity trends for the Insights view.
type Stats struct {
	TotalFrames    int       `json:"total_frames"`
	FramesToday    int       `json:"frames_today"`
	TotalBytes     int64     `json:"total_bytes"`
	ImageBytes     int64     `json:"image_bytes"`
	ThumbBytes     int64     `json:"thumb_bytes"`
	IndexBytes     int64     `json:"index_bytes"`
	OldestFrame    time.Time `json:"oldest_frame,omitempty"`
	NewestFrame    time.Time `json:"newest_frame,omitempty"`
	TopApps        []AppStat `json:"top_apps"`
	HourlyActivity [24]int   `json:"hourly_activity"`
}

// Store is the persistence contract used by OCR workers, pruners, and the HTTP API.
type Store interface {
	SaveFrame(f Frame, imageData, thumbData []byte) error
	GetFrame(id string) (Frame, error)
	LoadFrameImage(f Frame) ([]byte, error)
	LoadFrameThumb(f Frame) ([]byte, error)
	DeleteFrame(id string) error
	DeleteRange(from, to time.Time) (int, error)
	Search(q SearchQuery) (SearchResult, error)
	Timeline(q TimelineQuery) (TimelinePage, error)
	Stats() (Stats, error)
	Prune(retentionDays int, maxStorageBytes int64) (int, error)
	Flush() error
	Close() error
}

// indexDoc is the minimal searchable projection stored inside the in-memory Bleve index.
type indexDoc struct {
	Text        string `json:"text"`
	AppName     string `json:"app_name"`
	WindowTitle string `json:"window_title"`
}

// snapshotPayload is persisted encrypted to disk as index.enc.
type snapshotPayload struct {
	Version int     `json:"version"`
	Frames  []Frame `json:"frames"`
}

// DiskStore keeps encrypted frame blobs on disk and an in-memory Bleve index
// backed by an encrypted, gzip-compressed snapshot (index.enc). Zero plaintext
// OCR text or screenshots are written to disk.
type DiskStore struct {
	dataDir string
	enc     *Encryptor

	mu     sync.RWMutex
	index  bleve.Index
	frames map[string]Frame
	dirty  bool
	closed bool
}

// NewDiskStore initializes the encrypted store and restores the in-memory search index.
func NewDiskStore(dataDir string, enc *Encryptor) (*DiskStore, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "frames"), 0700); err != nil {
		return nil, fmt.Errorf("create frames dir: %w", err)
	}

	idx, err := newMemIndex()
	if err != nil {
		return nil, fmt.Errorf("init memory index: %w", err)
	}

	s := &DiskStore{
		dataDir: dataDir,
		enc:     enc,
		index:   idx,
		frames:  make(map[string]Frame),
	}

	if err := s.loadSnapshot(); err != nil {
		_ = idx.Close()
		return nil, fmt.Errorf("load index snapshot: %w", err)
	}

	return s, nil
}

func newMemIndex() (bleve.Index, error) {
	mapping := bleve.NewIndexMapping()
	return bleve.NewMemOnly(mapping)
}

// ValidateID checks that a frame ID is safe for filesystem paths.
func ValidateID(id string) error {
	if !validIDPattern.MatchString(id) {
		return ErrInvalidID
	}
	return nil
}

// SaveFrame encrypts and persists the image, optional thumbnail, and OCR text,
// then indexes the frame in memory.
func (s *DiskStore) SaveFrame(f Frame, imageData, thumbData []byte) error {
	if err := ValidateID(f.ID); err != nil {
		return err
	}
	if f.Timestamp.IsZero() {
		f.Timestamp = time.Now()
	}

	dir := s.frameDir(f.Timestamp)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	encImage, err := s.enc.Encrypt(imageData)
	if err != nil {
		return fmt.Errorf("encrypt image: %w", err)
	}
	imgPath := filepath.Join(dir, f.ID+".png.enc")
	if err := writeFileAtomic(imgPath, encImage, 0600); err != nil {
		return fmt.Errorf("write image: %w", err)
	}
	f.SizeBytes = int64(len(encImage))

	if len(thumbData) > 0 {
		encThumb, err := s.enc.Encrypt(thumbData)
		if err != nil {
			return fmt.Errorf("encrypt thumb: %w", err)
		}
		thumbPath := filepath.Join(dir, f.ID+".thumb.enc")
		if err := writeFileAtomic(thumbPath, encThumb, 0600); err != nil {
			return fmt.Errorf("write thumb: %w", err)
		}
		f.ThumbBytes = int64(len(encThumb))
	}

	encText, err := s.enc.Encrypt([]byte(f.Text))
	if err != nil {
		return fmt.Errorf("encrypt text: %w", err)
	}
	txtPath := filepath.Join(dir, f.ID+".txt.enc")
	if err := writeFileAtomic(txtPath, encText, 0600); err != nil {
		return fmt.Errorf("write text: %w", err)
	}

	f.ImagePath = imgPath

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("store is closed")
	}

	doc := indexDoc{
		Text:        f.Text,
		AppName:     f.AppName,
		WindowTitle: f.WindowTitle,
	}
	if err := s.index.Index(f.ID, doc); err != nil {
		return fmt.Errorf("index frame: %w", err)
	}

	s.frames[f.ID] = f
	s.dirty = true
	return nil
}

// GetFrame returns a single frame by ID.
func (s *DiskStore) GetFrame(id string) (Frame, error) {
	if err := ValidateID(id); err != nil {
		return Frame{}, err
	}

	s.mu.RLock()
	f, ok := s.frames[id]
	s.mu.RUnlock()
	if !ok {
		return Frame{}, ErrNotFound
	}
	return f, nil
}

// LoadFrameImage decrypts and returns the full-resolution screenshot PNG.
func (s *DiskStore) LoadFrameImage(f Frame) ([]byte, error) {
	if err := ValidateID(f.ID); err != nil {
		return nil, err
	}
	path := filepath.Join(s.frameDir(f.Timestamp), f.ID+".png.enc")
	raw, err := os.ReadFile(path)
	if err != nil && f.ImagePath != "" && f.ImagePath != path {
		raw, err = os.ReadFile(f.ImagePath)
	}
	if err != nil {
		return nil, fmt.Errorf("read image: %w", err)
	}
	return s.enc.Decrypt(raw)
}

// LoadFrameThumb decrypts and returns the thumbnail JPEG, falling back to the
// full-resolution image if no thumbnail exists (e.g. legacy frames).
func (s *DiskStore) LoadFrameThumb(f Frame) ([]byte, error) {
	if err := ValidateID(f.ID); err != nil {
		return nil, err
	}
	path := filepath.Join(s.frameDir(f.Timestamp), f.ID+".thumb.enc")
	raw, err := os.ReadFile(path)
	if err == nil {
		return s.enc.Decrypt(raw)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read thumb: %w", err)
	}
	return s.LoadFrameImage(f)
}

// DeleteFrame removes encrypted blobs from disk and deletes the frame from the index.
func (s *DiskStore) DeleteFrame(id string) error {
	if err := ValidateID(id); err != nil {
		return err
	}

	s.mu.Lock()
	f, ok := s.frames[id]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	delete(s.frames, id)
	s.dirty = true
	_ = s.index.Delete(id)
	s.mu.Unlock()

	s.removeFrameFiles(f)
	return nil
}

// DeleteRange deletes all frames whose timestamp lies within [from, to].
func (s *DiskStore) DeleteRange(from, to time.Time) (int, error) {
	s.mu.Lock()
	var victims []Frame
	for id, f := range s.frames {
		if (!from.IsZero() && f.Timestamp.Before(from)) || (!to.IsZero() && f.Timestamp.After(to)) {
			continue
		}
		victims = append(victims, f)
		delete(s.frames, id)
		_ = s.index.Delete(id)
	}
	if len(victims) > 0 {
		s.dirty = true
	}
	s.mu.Unlock()

	for _, f := range victims {
		s.removeFrameFiles(f)
	}
	if len(victims) > 0 {
		_ = s.Flush()
	}
	return len(victims), nil
}

// Search performs full-text search with optional app and time-range filtering.
func (s *DiskStore) Search(sq SearchQuery) (SearchResult, error) {
	start := time.Now()
	limit := clampLimit(sq.Limit)
	offset := max(0, sq.Offset)
	queryText := strings.TrimSpace(sq.Query)

	s.mu.RLock()
	defer s.mu.RUnlock()

	appsSet := make(map[string]struct{})
	for _, f := range s.frames {
		if f.AppName != "" {
			appsSet[f.AppName] = struct{}{}
		}
	}
	apps := sortedKeys(appsSet)

	type scoredFrame struct {
		frame Frame
		score float64
	}
	var candidates []scoredFrame

	if queryText == "" {
		for _, f := range s.frames {
			if matchesFilters(f, sq.App, sq.From, sq.To) {
				candidates = append(candidates, scoredFrame{frame: f, score: 1})
			}
		}
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].frame.Timestamp.After(candidates[j].frame.Timestamp)
		})
	} else {
		q := buildBleveQuery(queryText)
		req := bleve.NewSearchRequestOptions(q, max(len(s.frames), 1), 0, false)
		res, err := s.index.Search(req)
		if err != nil {
			return SearchResult{}, fmt.Errorf("search index: %w", err)
		}
		for _, hit := range res.Hits {
			f, ok := s.frames[hit.ID]
			if !ok {
				continue
			}
			if !matchesFilters(f, sq.App, sq.From, sq.To) {
				continue
			}
			candidates = append(candidates, scoredFrame{frame: f, score: hit.Score})
		}

		// Fallback substring scan for partial words / symbols Tesseract often produces.
		if len(candidates) == 0 {
			needle := strings.ToLower(strings.Trim(queryText, `"`))
			if needle != "" {
				for _, f := range s.frames {
					if !matchesFilters(f, sq.App, sq.From, sq.To) {
						continue
					}
					if strings.Contains(strings.ToLower(f.Text), needle) ||
						strings.Contains(strings.ToLower(f.WindowTitle), needle) ||
						strings.Contains(strings.ToLower(f.AppName), needle) {
						candidates = append(candidates, scoredFrame{frame: f, score: 0.5})
					}
				}
			}
		}

		if sq.Sort == "newest" {
			sort.Slice(candidates, func(i, j int) bool {
				return candidates[i].frame.Timestamp.After(candidates[j].frame.Timestamp)
			})
		} else {
			sort.Slice(candidates, func(i, j int) bool {
				if candidates[i].score != candidates[j].score {
					return candidates[i].score > candidates[j].score
				}
				return candidates[i].frame.Timestamp.After(candidates[j].frame.Timestamp)
			})
		}
	}

	total := len(candidates)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)

	terms := extractTerms(queryText)
	hits := make([]SearchHit, 0, end-offset)
	for _, c := range candidates[offset:end] {
		snippet := makeSnippet(c.frame.Text, terms, 220)
		hits = append(hits, SearchHit{
			Frame:     c.frame,
			Snippet:   snippet,
			Highlight: highlightHTML(snippet, terms),
			Score:     c.score,
		})
	}

	return SearchResult{
		Hits:   hits,
		Total:  total,
		Apps:   apps,
		TookMS: time.Since(start).Milliseconds(),
	}, nil
}

// Timeline returns frames sorted newest-first along with calendar day summaries
// and 15-minute activity buckets for the selected window.
func (s *DiskStore) Timeline(tq TimelineQuery) (TimelinePage, error) {
	limit := clampLimit(tq.Limit)
	offset := max(0, tq.Offset)

	s.mu.RLock()
	defer s.mu.RUnlock()

	dayCounts := make(map[string]int)
	var filtered []Frame

	for _, f := range s.frames {
		if tq.App != "" && !strings.EqualFold(f.AppName, tq.App) {
			continue
		}
		dayKey := f.Timestamp.Local().Format("2006-01-02")
		dayCounts[dayKey]++

		if tq.Day != "" && dayKey != tq.Day {
			continue
		}
		if !tq.From.IsZero() && f.Timestamp.Before(tq.From) {
			continue
		}
		if !tq.To.IsZero() && f.Timestamp.After(tq.To) {
			continue
		}
		filtered = append(filtered, f)
	}

	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].Timestamp.After(filtered[j].Timestamp)
	})

	days := make([]DaySummary, 0, len(dayCounts))
	for d, c := range dayCounts {
		days = append(days, DaySummary{Day: d, Count: c})
	}
	sort.Slice(days, func(i, j int) bool {
		return days[i].Day > days[j].Day
	})

	bucketMap := make(map[int64]int)
	const bucketSize = 15 * time.Minute
	for _, f := range filtered {
		key := f.Timestamp.Truncate(bucketSize).Unix()
		bucketMap[key]++
	}
	buckets := make([]ActivityBucket, 0, len(bucketMap))
	for ts, c := range bucketMap {
		buckets = append(buckets, ActivityBucket{Time: time.Unix(ts, 0), Count: c})
	}
	sort.Slice(buckets, func(i, j int) bool {
		return buckets[i].Time.Before(buckets[j].Time)
	})

	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)

	return TimelinePage{
		Frames:  filtered[offset:end],
		Total:   total,
		Days:    days,
		Buckets: buckets,
	}, nil
}

// Stats computes vault metrics, storage usage, top apps, and hourly activity.
func (s *DiskStore) Stats() (Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var st Stats
	today := time.Now().Local().Format("2006-01-02")
	appCounts := make(map[string]int)

	for _, f := range s.frames {
		st.TotalFrames++
		st.ImageBytes += f.SizeBytes
		st.ThumbBytes += f.ThumbBytes

		local := f.Timestamp.Local()
		if local.Format("2006-01-02") == today {
			st.FramesToday++
		}
		st.HourlyActivity[local.Hour()]++

		if st.OldestFrame.IsZero() || f.Timestamp.Before(st.OldestFrame) {
			st.OldestFrame = f.Timestamp
		}
		if st.NewestFrame.IsZero() || f.Timestamp.After(st.NewestFrame) {
			st.NewestFrame = f.Timestamp
		}

		app := f.AppName
		if app == "" {
			app = "Unknown"
		}
		appCounts[app]++
	}

	if fi, err := os.Stat(filepath.Join(s.dataDir, indexSnapshotFile)); err == nil {
		st.IndexBytes = fi.Size()
	}
	st.TotalBytes = st.ImageBytes + st.ThumbBytes + st.IndexBytes

	apps := make([]AppStat, 0, len(appCounts))
	for name, count := range appCounts {
		apps = append(apps, AppStat{App: name, Count: count})
	}
	sort.Slice(apps, func(i, j int) bool {
		if apps[i].Count != apps[j].Count {
			return apps[i].Count > apps[j].Count
		}
		return apps[i].App < apps[j].App
	})
	if len(apps) > 10 {
		apps = apps[:10]
	}
	st.TopApps = apps

	return st, nil
}

// Prune removes frames older than retentionDays and oldest frames exceeding maxStorageBytes.
func (s *DiskStore) Prune(retentionDays int, maxStorageBytes int64) (int, error) {
	s.mu.Lock()
	all := make([]Frame, 0, len(s.frames))
	for _, f := range s.frames {
		all = append(all, f)
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].Timestamp.Before(all[j].Timestamp)
	})

	var cutoff time.Time
	if retentionDays > 0 {
		cutoff = time.Now().AddDate(0, 0, -retentionDays)
	}

	var totalBytes int64
	for _, f := range all {
		totalBytes += f.SizeBytes + f.ThumbBytes
	}

	var victims []Frame
	for _, f := range all {
		tooOld := !cutoff.IsZero() && f.Timestamp.Before(cutoff)
		overQuota := maxStorageBytes > 0 && totalBytes > maxStorageBytes
		if tooOld || overQuota {
			victims = append(victims, f)
			totalBytes -= f.SizeBytes + f.ThumbBytes
			delete(s.frames, f.ID)
			_ = s.index.Delete(f.ID)
		}
	}
	if len(victims) > 0 {
		s.dirty = true
	}
	s.mu.Unlock()

	for _, f := range victims {
		s.removeFrameFiles(f)
	}
	if len(victims) > 0 {
		if err := s.Flush(); err != nil {
			return len(victims), err
		}
	}
	return len(victims), nil
}

// Flush writes the encrypted compressed metadata snapshot atomically if dirty.
func (s *DiskStore) Flush() error {
	s.mu.Lock()
	if s.closed || !s.dirty {
		s.mu.Unlock()
		return nil
	}
	snapshot := snapshotPayload{
		Version: 1,
		Frames:  make([]Frame, 0, len(s.frames)),
	}
	for _, f := range s.frames {
		snapshot.Frames = append(snapshot.Frames, f)
	}
	s.dirty = false
	s.mu.Unlock()

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if err := json.NewEncoder(gw).Encode(snapshot); err != nil {
		_ = gw.Close()
		s.markDirty()
		return fmt.Errorf("encode snapshot: %w", err)
	}
	if err := gw.Close(); err != nil {
		s.markDirty()
		return fmt.Errorf("close gzip snapshot: %w", err)
	}

	sealed, err := s.enc.Encrypt(gzBuf.Bytes())
	if err != nil {
		s.markDirty()
		return fmt.Errorf("encrypt snapshot: %w", err)
	}

	path := filepath.Join(s.dataDir, indexSnapshotFile)
	if err := writeFileAtomic(path, sealed, 0600); err != nil {
		s.markDirty()
		return fmt.Errorf("write snapshot: %w", err)
	}
	return nil
}

// Close flushes any pending snapshot changes and closes the in-memory index.
func (s *DiskStore) Close() error {
	flushErr := s.Flush()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return flushErr
	}
	s.closed = true
	idxErr := s.index.Close()
	if flushErr != nil {
		return flushErr
	}
	return idxErr
}

func (s *DiskStore) markDirty() {
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
}

func (s *DiskStore) loadSnapshot() error {
	path := filepath.Join(s.dataDir, indexSnapshotFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read snapshot: %w", err)
	}

	plain, err := s.enc.Decrypt(raw)
	if err != nil {
		return fmt.Errorf("decrypt snapshot: %w", err)
	}

	gr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return fmt.Errorf("open gzip snapshot: %w", err)
	}
	defer gr.Close()

	data, err := io.ReadAll(gr)
	if err != nil {
		return fmt.Errorf("read gzip snapshot: %w", err)
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("decode snapshot: %w", err)
	}

	batch := s.index.NewBatch()
	for _, f := range payload.Frames {
		if ValidateID(f.ID) != nil {
			continue
		}
		s.frames[f.ID] = f
		doc := indexDoc{
			Text:        f.Text,
			AppName:     f.AppName,
			WindowTitle: f.WindowTitle,
		}
		if err := batch.Index(f.ID, doc); err != nil {
			return fmt.Errorf("batch index %s: %w", f.ID, err)
		}
	}
	if batch.Size() > 0 {
		if err := s.index.Batch(batch); err != nil {
			return fmt.Errorf("apply batch: %w", err)
		}
	}
	return nil
}

func (s *DiskStore) frameDir(t time.Time) string {
	return filepath.Join(s.dataDir, "frames", t.UTC().Format("2006/01/02"))
}

func (s *DiskStore) removeFrameFiles(f Frame) {
	dir := s.frameDir(f.Timestamp)
	for _, ext := range []string{".png.enc", ".thumb.enc", ".txt.enc"} {
		_ = os.Remove(filepath.Join(dir, f.ID+ext))
	}
}

// IDFromPath extracts the frame ID from a legacy image or text filename.
func IDFromPath(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, ".enc")
	base = strings.TrimSuffix(base, ".thumb")
	base = strings.TrimSuffix(base, ".txt")
	base = strings.TrimSuffix(base, ".png")
	return base
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}

func matchesFilters(f Frame, app string, from, to time.Time) bool {
	if app != "" && !strings.EqualFold(f.AppName, app) {
		return false
	}
	if !from.IsZero() && f.Timestamp.Before(from) {
		return false
	}
	if !to.IsZero() && f.Timestamp.After(to) {
		return false
	}
	return true
}

func buildBleveQuery(input string) query.Query {
	bq := bleve.NewBooleanQuery()
	trimmed := strings.TrimSpace(input)

	// Phrase search if wrapped in quotes.
	if len(trimmed) >= 2 && strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) {
		pq := bleve.NewMatchPhraseQuery(strings.Trim(trimmed, `"`))
		bq.AddMust(pq)
		return bq
	}

	mq := bleve.NewMatchQuery(trimmed)
	mq.Fuzziness = 1
	bq.AddShould(mq)

	exact := bleve.NewMatchQuery(trimmed)
	exact.SetBoost(3)
	bq.AddShould(exact)

	return bq
}

func extractTerms(query string) []string {
	clean := strings.TrimSpace(strings.Trim(query, `"`))
	if clean == "" {
		return nil
	}
	raw := strings.Fields(clean)
	terms := make([]string, 0, len(raw))
	seen := make(map[string]struct{})
	for _, r := range raw {
		t := strings.ToLower(strings.Trim(r, `"'.,:;!?()[]{}`))
		if len(t) < 2 {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		terms = append(terms, t)
	}
	// Highlight longer terms first to avoid partial overlaps.
	sort.Slice(terms, func(i, j int) bool {
		return len(terms[i]) > len(terms[j])
	})
	return terms
}

func makeSnippet(text string, terms []string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" {
		return ""
	}
	if utf8.RuneCountInString(collapsed) <= maxRunes {
		return collapsed
	}

	lower := strings.ToLower(collapsed)
	byteIdx := 0
	for _, t := range terms {
		if idx := strings.Index(lower, t); idx >= 0 {
			byteIdx = idx
			break
		}
	}

	runes := []rune(collapsed)
	runePos := utf8.RuneCountInString(collapsed[:byteIdx])
	start := max(0, runePos-maxRunes/3)
	end := min(len(runes), start+maxRunes)
	if end-start < maxRunes && start > 0 {
		start = max(0, end-maxRunes)
	}

	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}

// highlightHTML escapes text for safe HTML rendering and wraps matched terms in <mark>.
func highlightHTML(snippet string, terms []string) string {
	escaped := html.EscapeString(snippet)
	if len(terms) == 0 || escaped == "" {
		return escaped
	}
	escapedTerms := make([]string, 0, len(terms))
	for _, t := range terms {
		escapedTerms = append(escapedTerms, regexp.QuoteMeta(html.EscapeString(t)))
	}
	re, err := regexp.Compile("(?i)(" + strings.Join(escapedTerms, "|") + ")")
	if err != nil {
		return escaped
	}
	return re.ReplaceAllString(escaped, "<mark>$1</mark>")
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
