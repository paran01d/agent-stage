package store

import (
	"strings"
	"testing"
)

func TestCreateAppendAndList(t *testing.T) {
	s := New()
	st, err := s.Create(CreateRequest{Title: "build", Kind: KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if st.ID == "" || st.Status != StatusRunning {
		t.Fatalf("unexpected stream: %+v", st)
	}
	if _, err := s.Append(st.ID, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	got, buf, ok := s.Get(st.ID)
	if !ok {
		t.Fatal("missing stream")
	}
	if got.Seq != 1 || string(buf) != "hello\n" {
		t.Fatalf("seq=%d buf=%q", got.Seq, buf)
	}
	list := s.List()
	if len(list) != 1 || list[0].ID != st.ID {
		t.Fatalf("list=%v", list)
	}
}

func TestCloseSetsStatus(t *testing.T) {
	s := New()
	st, err := s.Create(CreateRequest{Title: "x", Kind: KindLog})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.Close(st.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if closed.Status != StatusError || closed.ExitCode == nil || *closed.ExitCode != 2 {
		t.Fatalf("closed=%+v", closed)
	}
}

func TestTruncateOnNewline(t *testing.T) {
	s := New()
	s.maxBytes = 16
	st, err := s.Create(CreateRequest{Title: "x", Kind: KindLog})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(st.ID, []byte("aaaa\nbbbb\ncccc\n")); err != nil {
		t.Fatal(err)
	}
	_, buf, _ := s.Get(st.ID)
	if len(buf) > 16 {
		t.Fatalf("buf too large: %q", buf)
	}
	if !strings.Contains(string(buf), "cccc\n") {
		t.Fatalf("expected tail kept, got %q", buf)
	}
}

func TestSubscribeSnapshotAndEvents(t *testing.T) {
	s := New()
	st, err := s.Create(CreateRequest{Title: "one", Kind: KindLog})
	if err != nil {
		t.Fatal(err)
	}
	id, ch := s.Subscribe(8)
	defer s.Unsubscribe(id)
	ev := <-ch
	if ev.Type != EventSnapshot || len(ev.Streams) != 1 {
		t.Fatalf("snapshot=%+v", ev)
	}
	if _, err := s.Append(st.ID, []byte("line\n")); err != nil {
		t.Fatal(err)
	}
	ev = <-ch
	if ev.Type != EventAppend || ev.Data != "line\n" {
		t.Fatalf("append=%+v", ev)
	}
}

func TestFocusCountsViewers(t *testing.T) {
	s := New()
	if n := s.Focus("", ""); n != 0 {
		t.Fatalf("empty viewers %d", n)
	}
	id, ch := s.Subscribe(8)
	defer s.Unsubscribe(id)
	<-ch
	got := make(chan Event, 1)
	go func() {
		for ev := range ch {
			if ev.Type == EventFocus {
				got <- ev
				return
			}
		}
	}()
	if n := s.Focus("s_1", "sess"); n != 1 {
		t.Fatalf("viewers %d", n)
	}
	ev := <-got
	if ev.StreamID != "s_1" || ev.SessionID != "sess" {
		t.Fatalf("focus %+v", ev)
	}
}

func TestCreateKeepsSession(t *testing.T) {
	s := New()
	st, err := s.Create(CreateRequest{
		Title:        "log",
		Kind:         KindLog,
		SessionID:    "sess-1",
		SessionTitle: "Houston work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.SessionID != "sess-1" || st.SessionTitle != "Houston work" {
		t.Fatalf("session %+v", st)
	}
}

func TestSetSessionTitleUpdatesGroup(t *testing.T) {
	s := New()
	a, err := s.Create(CreateRequest{Title: "one", Kind: KindLog, SessionID: "sess-1", SessionTitle: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(CreateRequest{Title: "two", Kind: KindLog, SessionID: "sess-1", SessionTitle: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Create(CreateRequest{Title: "other", Kind: KindLog, SessionID: "sess-2", SessionTitle: "Keep"})
	if err != nil {
		t.Fatal(err)
	}
	id, ch := s.Subscribe(8)
	defer s.Unsubscribe(id)
	if ev := <-ch; ev.Type != EventSnapshot {
		t.Fatalf("snapshot=%+v", ev)
	}
	if n := s.SetSessionTitle("sess-1", "Renamed in Grok"); n != 2 {
		t.Fatalf("updated %d", n)
	}
	ev := <-ch
	if ev.Type != EventSession || ev.SessionID != "sess-1" || ev.SessionTitle != "Renamed in Grok" {
		t.Fatalf("event %+v", ev)
	}
	gotA, _, _ := s.Get(a.ID)
	gotB, _, _ := s.Get(b.ID)
	gotOther, _, _ := s.Get(other.ID)
	if gotA.SessionTitle != "Renamed in Grok" || gotB.SessionTitle != "Renamed in Grok" {
		t.Fatalf("a=%q b=%q", gotA.SessionTitle, gotB.SessionTitle)
	}
	if gotA.Meta["session_title"] != "Renamed in Grok" {
		t.Fatalf("meta %+v", gotA.Meta)
	}
	if gotOther.SessionTitle != "Keep" {
		t.Fatalf("other %+v", gotOther)
	}
	if n := s.SetSessionTitle("sess-1", "Renamed in Grok"); n != 0 {
		t.Fatalf("expected no-op, got %d", n)
	}
}

func TestCreateRefreshesSiblingSessionTitle(t *testing.T) {
	s := New()
	old, err := s.Create(CreateRequest{Title: "one", Kind: KindLog, SessionID: "sess-1", SessionTitle: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(CreateRequest{Title: "two", Kind: KindLog, SessionID: "sess-1", SessionTitle: "New"}); err != nil {
		t.Fatal(err)
	}
	got, _, _ := s.Get(old.ID)
	if got.SessionTitle != "New" {
		t.Fatalf("sibling title %q", got.SessionTitle)
	}
}

func TestParseKind(t *testing.T) {
	k, err := ParseKind("Markdown")
	if err != nil || k != KindMarkdown {
		t.Fatalf("got %q %v", k, err)
	}
	if _, err := ParseKind("nope"); err == nil {
		t.Fatal("expected error")
	}
}
