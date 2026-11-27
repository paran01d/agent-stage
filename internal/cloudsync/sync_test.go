package cloudsync

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/paran01d/agent-stage/internal/gcs"
	"github.com/paran01d/agent-stage/internal/store"
)

func TestFlushHydrateRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	created, err := st.Create(store.CreateRequest{Title: "build", Kind: store.KindLog, SessionID: "sess", SessionTitle: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(created.ID, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shares.json"), []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mem := gcs.NewMem()
	f := NewFlusher(mem, Prefix, dir)
	if err := f.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	other := t.TempDir()
	if err := Hydrate(ctx, mem, Prefix, other); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	got, body, ok := loaded.Get(created.ID)
	if !ok || string(body) != "hello\n" || got.Title != "build" || got.SessionTitle != "Work" {
		t.Fatalf("loaded %+v %q ok=%v", got, body, ok)
	}
	if _, err := os.Stat(filepath.Join(other, "shares.json")); err != nil {
		t.Fatal(err)
	}

	if !st.Delete(created.ID) {
		t.Fatal("delete")
	}
	if err := f.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	third := t.TempDir()
	if err := Hydrate(ctx, mem, Prefix, third); err != nil {
		t.Fatal(err)
	}
	again, err := store.Open(third)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := again.Get(created.ID); ok {
		t.Fatal("deleted stream came back")
	}
}

func TestLockLoser(t *testing.T) {
	ctx := context.Background()
	mem := gcs.NewMem()
	a := NewLock(mem, LockName, "a", time.Minute)
	b := NewLock(mem, LockName, "b", time.Minute)
	a.now = func() time.Time { return time.Unix(1000, 0) }
	b.now = a.now
	if err := a.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Acquire(ctx); err != ErrHeld {
		t.Fatalf("second acquire: %v", err)
	}
	if err := a.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Acquire(ctx); err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
}

func TestLockTakeoverAfterExpiry(t *testing.T) {
	ctx := context.Background()
	mem := gcs.NewMem()
	now := time.Unix(1000, 0)
	a := NewLock(mem, LockName, "a", time.Second)
	b := NewLock(mem, LockName, "b", time.Minute)
	a.now = func() time.Time { return now }
	if err := a.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	b.now = func() time.Time { return now.Add(2 * time.Second) }
	if err := b.Acquire(ctx); err != nil {
		t.Fatalf("stale lock: %v", err)
	}
}
