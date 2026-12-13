package archive

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBookRoundTripAndSecondPut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.json")
	b := NewBook(path)
	if err := b.Load(); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 11, 2, 3, 4, 5, 0, time.UTC)
	rec := Record{
		StreamID:    "s_one",
		DriveFileID: "file-1",
		Title:       "pic",
		Kind:        "image",
		Bytes:       4,
		SavedAt:     when,
		Name:        "2026-11-02 pic.png",
	}
	if err := b.Put(rec); err != nil {
		t.Fatal(err)
	}
	rec.Bytes = 9
	rec.DriveFileID = "file-1"
	rec.SavedAt = when.Add(time.Hour)
	if err := b.Put(rec); err != nil {
		t.Fatal(err)
	}
	again := NewBook(path)
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	list := again.List()
	if len(list) != 1 || list[0].Bytes != 9 || list[0].DriveFileID != "file-1" {
		t.Fatalf("list %+v", list)
	}
	if err := again.DropMissing(map[string]struct{}{}); err != nil {
		t.Fatal(err)
	}
	if len(again.List()) != 0 {
		t.Fatal("expected drop")
	}
}

func TestObjectName(t *testing.T) {
	when := time.Date(2026, 1, 2, 15, 0, 0, 0, time.FixedZone("local", 10*3600))
	got := ObjectName("a/b: pic.png", "image", "image/png", when)
	if got != "2026-01-02 a b pic.png" {
		t.Fatalf("name %q", got)
	}
	got = ObjectName("take", "audio", "audio/wav", when)
	if got != "2026-01-02 take.wav" {
		t.Fatalf("audio %q", got)
	}
}
