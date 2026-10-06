package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPersistRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.Create(CreateRequest{Title: "okteto up", Kind: KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(st.ID, []byte("line one\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(st.ID, []byte("line two\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(st.ID, 0); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, buf, ok := s2.Get(st.ID)
	if !ok {
		t.Fatal("stream missing after reload")
	}
	if got.Title != "okteto up" || got.Status != StatusDone {
		t.Fatalf("meta %+v", got)
	}
	if string(buf) != "line one\nline two\n" {
		t.Fatalf("body %q", buf)
	}
	if _, err := os.Stat(filepath.Join(dir, st.ID, "meta.json")); err != nil {
		t.Fatal(err)
	}
}

func TestPersistSessionTitle(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.Create(CreateRequest{Title: "log", Kind: KindLog, SessionID: "sess-1", SessionTitle: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	if n := s.SetSessionTitle("sess-1", "Renamed"); n != 1 {
		t.Fatalf("updated %d", n)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _, ok := s2.Get(st.ID)
	if !ok || got.SessionTitle != "Renamed" {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
}

func TestPersistDeleteRemovesFiles(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.Create(CreateRequest{Title: "tmp", Kind: KindText})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Delete(st.ID) {
		t.Fatal("delete failed")
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s2.Get(st.ID); ok {
		t.Fatal("deleted stream came back")
	}
}
