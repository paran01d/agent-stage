package share

import (
	"context"
	"path/filepath"
	"testing"
)

func TestBookMintReuseRevoke(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shares.json")
	b := NewBook(path)
	ctx := context.Background()
	first, err := b.Share(ctx, "s_one", "https://stage.example")
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.Share(ctx, "s_one", "https://stage.example")
	if err != nil {
		t.Fatal(err)
	}
	if first != second || first == "https://stage.example/s/" {
		t.Fatalf("link %q then %q", first, second)
	}
	id, ok := b.Resolve(first[len("https://stage.example/s/"):])
	if !ok || id != "s_one" {
		t.Fatalf("resolve %q %v", id, ok)
	}

	loaded := NewBook(path)
	if err := loaded.Load(); err != nil {
		t.Fatal(err)
	}
	again, ok := loaded.Current(ctx, "s_one", "https://stage.example")
	if !ok || again != first {
		t.Fatalf("reloaded %q %v", again, ok)
	}
	if err := loaded.Stop(ctx, "s_one"); err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.Resolve(first[len("https://stage.example/s/"):]); ok {
		t.Fatal("token still resolved")
	}
}
