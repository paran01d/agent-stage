package share

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"sync"
)

// Record is one share link, persisted next to the stream bodies.
type Record struct {
	StreamID string `json:"stream_id"`
	Token    string `json:"token"`
}

// Book maps a stream to an unguessable token. The token is the whole secret.
type Book struct {
	mu       sync.Mutex
	byStream map[string]string
	byToken  map[string]string
	path     string
}

func NewBook(path string) *Book {
	return &Book{
		byStream: map[string]string{},
		byToken:  map[string]string{},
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
	var recs []Record
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, &recs); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.byStream = map[string]string{}
	b.byToken = map[string]string{}
	for _, rec := range recs {
		if rec.StreamID == "" || rec.Token == "" {
			continue
		}
		b.byStream[rec.StreamID] = rec.Token
		b.byToken[rec.Token] = rec.StreamID
	}
	return nil
}

// Share returns the link for id, minting one on the first call.
func (b *Book) Share(_ context.Context, id, publicBase string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tok, ok := b.byStream[id]
	if !ok {
		var err error
		tok, err = newToken()
		if err != nil {
			return "", err
		}
		b.byStream[id] = tok
		b.byToken[tok] = id
		if err := b.persistLocked(); err != nil {
			delete(b.byStream, id)
			delete(b.byToken, tok)
			return "", err
		}
	}
	return link(publicBase, tok), nil
}

func (b *Book) Current(_ context.Context, id, publicBase string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tok, ok := b.byStream[id]
	if !ok {
		return "", false
	}
	return link(publicBase, tok), true
}

func (b *Book) Stop(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	tok, ok := b.byStream[id]
	if !ok {
		return nil
	}
	delete(b.byStream, id)
	delete(b.byToken, tok)
	return b.persistLocked()
}

func (b *Book) Resolve(token string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id, ok := b.byToken[token]
	return id, ok
}

func (b *Book) persistLocked() error {
	if b.path == "" {
		return nil
	}
	recs := make([]Record, 0, len(b.byStream))
	for id, tok := range b.byStream {
		recs = append(recs, Record{StreamID: id, Token: tok})
	}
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

func link(base, token string) string {
	return strings.TrimRight(base, "/") + "/s/" + token
}

func newToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}
