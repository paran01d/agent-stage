package cloudsync

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/paran01d/agent-stage/internal/gcs"
)

const (
	// Prefix is the object prefix for the board. The lock object sits beside it.
	Prefix   = "board/"
	LockName = "board/lock.json"
)

// Hydrate copies every board object except the lock into dir.
func Hydrate(ctx context.Context, b gcs.Bucket, prefix, dir string) error {
	prefix = cleanPrefix(prefix)
	objs, err := b.List(ctx, prefix)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, obj := range objs {
		rel := strings.TrimPrefix(obj.Name, prefix)
		if rel == "" || rel == "lock.json" || strings.Contains(rel, "..") {
			continue
		}
		full, err := b.Get(ctx, obj.Name)
		if err != nil {
			if errors.Is(err, gcs.ErrNotFound) {
				continue
			}
			return err
		}
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, full.Body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Flusher uploads files whose contents changed and deletes objects it previously uploaded that are gone.
type Flusher struct {
	Bucket gcs.Bucket
	Prefix string
	Dir    string

	mu     sync.Mutex
	hashes map[string][32]byte
}

func NewFlusher(b gcs.Bucket, prefix, dir string) *Flusher {
	return &Flusher{
		Bucket: b,
		Prefix: cleanPrefix(prefix),
		Dir:    dir,
		hashes: map[string][32]byte{},
	}
}

func (f *Flusher) Flush(ctx context.Context) error {
	local := map[string][32]byte{}
	err := filepath.WalkDir(f.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(f.Dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "lock.json" || strings.Contains(rel, "..") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		local[rel] = sha256.Sum256(body)
		return nil
	})
	if err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	for rel, sum := range local {
		if prev, ok := f.hashes[rel]; ok && prev == sum {
			continue
		}
		body, err := os.ReadFile(filepath.Join(f.Dir, filepath.FromSlash(rel)))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if _, err := f.Bucket.Put(ctx, f.Prefix+rel, body, nil); err != nil {
			return err
		}
		f.hashes[rel] = sum
	}
	for rel := range f.hashes {
		if _, ok := local[rel]; ok {
			continue
		}
		if err := f.Bucket.Delete(ctx, f.Prefix+rel); err != nil && !errors.Is(err, gcs.ErrNotFound) {
			return err
		}
		delete(f.hashes, rel)
	}
	return nil
}

type lockFile struct {
	Holder string    `json:"holder"`
	Until  time.Time `json:"until"`
}

// Lock is the single-writer lease. A holder refreshes it; a stale lease can be taken.
type Lock struct {
	Bucket gcs.Bucket
	Name   string
	Holder string
	TTL    time.Duration
	now    func() time.Time
}

func NewLock(b gcs.Bucket, name, holder string, ttl time.Duration) *Lock {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &Lock{Bucket: b, Name: name, Holder: holder, TTL: ttl, now: time.Now}
}

var ErrHeld = errors.New("cloudsync: lock held")

func (l *Lock) Acquire(ctx context.Context) error {
	return l.cas(ctx, false)
}

func (l *Lock) Refresh(ctx context.Context) error {
	return l.cas(ctx, true)
}

func (l *Lock) Release(ctx context.Context) error {
	obj, err := l.Bucket.Get(ctx, l.Name)
	if errors.Is(err, gcs.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var cur lockFile
	if err := json.Unmarshal(obj.Body, &cur); err != nil {
		return err
	}
	if cur.Holder != l.Holder {
		return nil
	}
	cur.Until = l.now().Add(-time.Second)
	body, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	_, err = l.Bucket.Put(ctx, l.Name, body, &obj.Generation)
	if errors.Is(err, gcs.ErrPrecondition) {
		return nil
	}
	return err
}

func (l *Lock) cas(ctx context.Context, refresh bool) error {
	obj, err := l.Bucket.Get(ctx, l.Name)
	match := int64(0)
	if err == nil {
		var cur lockFile
		if json.Unmarshal(obj.Body, &cur) == nil {
			alive := cur.Until.After(l.now())
			if alive && cur.Holder != l.Holder {
				return ErrHeld
			}
			if refresh && cur.Holder != l.Holder {
				return ErrHeld
			}
		}
		match = obj.Generation
	} else if !errors.Is(err, gcs.ErrNotFound) {
		return err
	} else if refresh {
		return ErrHeld
	}
	body, err := json.Marshal(lockFile{Holder: l.Holder, Until: l.now().Add(l.TTL)})
	if err != nil {
		return err
	}
	_, err = l.Bucket.Put(ctx, l.Name, body, &match)
	if errors.Is(err, gcs.ErrPrecondition) {
		return ErrHeld
	}
	return err
}

func cleanPrefix(prefix string) string {
	if prefix == "" {
		return Prefix
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix
}
