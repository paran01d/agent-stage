package cli

import (
	"testing"

	"github.com/paran01d/agent-stage/internal/store"
)

func TestKindFromPathMedia(t *testing.T) {
	cases := []struct {
		path string
		kind store.Kind
		mime string
	}{
		{"take.wav", store.KindAudio, "audio/wav"},
		{"take.mp3", store.KindAudio, "audio/mpeg"},
		{"take.m4a", store.KindAudio, "audio/mp4"},
		{"clip.mp4", store.KindVideo, "video/mp4"},
		{"clip.webm", store.KindVideo, "video/webm"},
		{"pic.png", store.KindImage, "image/png"},
	}
	for _, tc := range cases {
		if got := kindFromPath(tc.path); got != tc.kind {
			t.Fatalf("%s kind %s", tc.path, got)
		}
		if got := contentTypeFor(tc.kind, tc.path); got != tc.mime {
			t.Fatalf("%s mime %s", tc.path, got)
		}
	}
	if contentLimit(store.KindLog) != store.DefaultMaxBytes {
		t.Fatal("text limit")
	}
	if contentLimit(store.KindAudio) != store.DefaultMaxMediaBytes {
		t.Fatal("media limit")
	}
}
