package archive

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
	"time"
)

// Record is one stream copied to Drive. The index lives beside the
// stream directory, so clean cannot remove it.
type Record struct {
	StreamID     string    `json:"stream_id"`
	DriveFileID  string    `json:"drive_file_id"`
	Title        string    `json:"title"`
	Kind         string    `json:"kind"`
	ContentType  string    `json:"content_type,omitempty"`
	SessionTitle string    `json:"session_title,omitempty"`
	Bytes        int       `json:"bytes"`
	SavedAt      time.Time `json:"saved_at"`
	WebViewLink  string    `json:"web_view_link,omitempty"`
	Name         string    `json:"name,omitempty"`
}

// Book is the local index of saved streams, keyed by stream id.
type Book struct {
	mu       sync.Mutex
	byStream map[string]Record
	path     string
}

func NewBook(path string) *Book {
	return &Book{
		byStream: map[string]Record{},
		path:     path,
	}
}

func (b *Book) Load() error {
	if b.path == "" {
		return nil
	}
	raw, err := os.ReadFile(b.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var recs []Record
	if err := json.Unmarshal(raw, &recs); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.byStream = map[string]Record{}
	for _, rec := range recs {
		if rec.StreamID == "" || rec.DriveFileID == "" {
			continue
		}
		b.byStream[rec.StreamID] = rec
	}
	return nil
}

func (b *Book) Get(streamID string) (Record, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec, ok := b.byStream[streamID]
	return rec, ok
}

func (b *Book) List() []Record {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Record, 0, len(b.byStream))
	for _, rec := range b.byStream {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SavedAt.Equal(out[j].SavedAt) {
			return out[i].StreamID < out[j].StreamID
		}
		return out[i].SavedAt.After(out[j].SavedAt)
	})
	return out
}

// Put inserts or replaces the record for its stream id.
func (b *Book) Put(rec Record) error {
	if rec.StreamID == "" || rec.DriveFileID == "" {
		return os.ErrInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if rec.SavedAt.IsZero() {
		if prev, ok := b.byStream[rec.StreamID]; ok && !prev.SavedAt.IsZero() {
			rec.SavedAt = prev.SavedAt
		} else {
			rec.SavedAt = time.Now().UTC()
		}
	}
	b.byStream[rec.StreamID] = rec
	return b.persistLocked()
}

func (b *Book) Delete(streamID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.byStream[streamID]; !ok {
		return nil
	}
	delete(b.byStream, streamID)
	return b.persistLocked()
}

// DropMissing removes records whose Drive file id is not in ids.
func (b *Book) DropMissing(ids map[string]struct{}) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := false
	for id, rec := range b.byStream {
		if _, ok := ids[rec.DriveFileID]; ok {
			continue
		}
		delete(b.byStream, id)
		changed = true
	}
	if !changed {
		return nil
	}
	return b.persistLocked()
}

func (b *Book) persistLocked() error {
	if b.path == "" {
		return nil
	}
	recs := make([]Record, 0, len(b.byStream))
	for _, rec := range b.byStream {
		recs = append(recs, rec)
	}
	sort.Slice(recs, func(i, j int) bool {
		return recs[i].StreamID < recs[j].StreamID
	})
	raw, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}
