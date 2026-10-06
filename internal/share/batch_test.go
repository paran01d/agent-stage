package share

import (
	"bytes"
	"strings"
	"testing"

	"github.com/paran01d/agent-stage/internal/store"
)

func TestAppendHoldsUntilFlushAndClears(t *testing.T) {
	b := NewBatch(ModeAppend, 200)
	if _, _, ok := b.Pending(); ok {
		t.Fatal("empty batch reported a body")
	}
	b.Append([]byte("aaa\n"))
	b.Append([]byte("bbb\n"))
	body, omitted, ok := b.Pending()
	if !ok || omitted != 0 || string(body) != "aaa\nbbb\n" {
		t.Fatalf("body=%q omitted=%d ok=%v", body, omitted, ok)
	}
	// A second look does not drop the bytes; Ack does.
	again, _, ok := b.Pending()
	if !ok || string(again) != string(body) {
		t.Fatalf("pending changed before ack: %q", again)
	}
	b.Ack()
	if _, _, ok := b.Pending(); ok {
		t.Fatal("acked batch still pending")
	}
}

func TestAppendKeepsTailWhenOverLimit(t *testing.T) {
	b := NewBatch(ModeAppend, 64)
	b.Append(bytes.Repeat([]byte("a"), 100))
	b.Append([]byte("\nTAIL\n"))
	body, omitted, ok := b.Pending()
	if !ok {
		t.Fatal("expected a body")
	}
	if omitted == 0 || !strings.Contains(string(body), "omitted") || !strings.HasSuffix(string(body), "TAIL\n") {
		t.Fatalf("body=%q omitted=%d", body, omitted)
	}
	if len(body) > 64 {
		t.Fatalf("body longer than max: %d", len(body))
	}
}

func TestReplacePublishesLatestOnly(t *testing.T) {
	b := NewBatch(ModeReplace, 200)
	b.Seed([]byte("v1"))
	b.Replace([]byte("v1"))
	if _, _, ok := b.Pending(); ok {
		t.Fatal("unchanged document should not publish")
	}
	b.Replace([]byte("v2"))
	b.Replace([]byte("v3"))
	body, _, ok := b.Pending()
	if !ok || string(body) != "v3" {
		t.Fatalf("body=%q ok=%v", body, ok)
	}
}

func TestModeOf(t *testing.T) {
	if ModeOf(store.KindLog) != ModeAppend || ModeOf(store.KindMarkdown) != ModeReplace || ModeOf(store.KindImage) != ModeBinary {
		t.Fatalf("log=%v md=%v img=%v", ModeOf(store.KindLog), ModeOf(store.KindMarkdown), ModeOf(store.KindImage))
	}
}
