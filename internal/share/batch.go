package share

import (
	"bytes"
	"fmt"
	"unicode/utf8"

	"github.com/paran01d/agent-stage/internal/store"
)

// InlineLimit stays under ntfy.sh's 4096-byte message body cap, including
// the omission prefix format() may add.
const InlineLimit = 3800

// EncryptedPlainLimit is the plaintext budget once the body is wrapped in
// JSON, sealed with AES-GCM, and base64-encoded into one ntfy message.
const EncryptedPlainLimit = 2400

const prefixReserve = 48

type Mode int

const (
	ModeAppend Mode = iota
	ModeReplace
	ModeBinary
)

// Batch holds live output in memory and emits at most one body per Flush.
// Append mode keeps the newest bytes once the batch exceeds max. Replace
// mode keeps the latest document. Binary mode keeps the latest bytes whole.
type Batch struct {
	mode     Mode
	max      int
	buf      []byte
	accepted []byte
	omitted  int
	dirty    bool
}

func NewBatch(mode Mode, max int) *Batch {
	if max <= 0 {
		max = InlineLimit
	}
	return &Batch{mode: mode, max: max}
}

func ModeOf(kind store.Kind) Mode {
	switch kind {
	case store.KindImage:
		return ModeBinary
	case store.KindLog:
		return ModeAppend
	default:
		return ModeReplace
	}
}

func (b *Batch) Append(p []byte) {
	if len(p) == 0 || b.mode != ModeAppend {
		return
	}
	b.buf = append(b.buf, p...)
	b.dirty = true
	b.shrink()
}

// Replace records a new document. An identical body is ignored so a quiet
// stream does not publish again.
func (b *Batch) Replace(p []byte) {
	if b.mode == ModeAppend {
		return
	}
	if b.mode == ModeReplace && len(p) == 0 {
		p = []byte("(empty)\n")
	}
	if bytes.Equal(b.accepted, p) {
		return
	}
	b.accepted = append(b.accepted[:0], p...)
	b.buf = append(b.buf[:0], p...)
	b.omitted = 0
	b.dirty = true
	if b.mode != ModeBinary {
		b.shrink()
	}
}

// Seed remembers content that was already published.
func (b *Batch) Seed(p []byte) {
	if b.mode == ModeReplace && len(p) == 0 {
		p = []byte("(empty)\n")
	}
	b.accepted = append(b.accepted[:0], p...)
	b.buf = nil
	b.omitted = 0
	b.dirty = false
}

// Pending is the body that would be published. The batch stays intact until Ack.
func (b *Batch) Pending() (body []byte, omitted int, ok bool) {
	if !b.dirty || (len(b.buf) == 0 && b.omitted == 0) {
		return nil, 0, false
	}
	if b.mode == ModeBinary {
		return append([]byte(nil), b.buf...), 0, true
	}
	body, omitted = format(b.buf, b.omitted, b.max)
	if len(body) == 0 {
		return nil, 0, false
	}
	return body, omitted, true
}

func (b *Batch) Ack() {
	b.dirty = false
	b.buf = nil
	b.omitted = 0
}

func (b *Batch) shrink() {
	room := b.max - prefixReserve
	if room < 1 {
		room = b.max
	}
	if len(b.buf) <= room {
		return
	}
	drop := len(b.buf) - room
	if i := bytes.IndexByte(b.buf[drop:], '\n'); i >= 0 && drop+i+1 < len(b.buf) {
		drop += i + 1
	}
	b.omitted += drop
	b.buf = append([]byte(nil), trimUTF8Front(b.buf[drop:])...)
}

func format(buf []byte, omitted, max int) ([]byte, int) {
	body := trimUTF8Front(buf)
	if omitted <= 0 {
		if max > 0 && len(body) > max {
			drop := len(body) - max
			omitted = drop
			body = trimUTF8Front(body[drop:])
		} else {
			return append([]byte(nil), body...), 0
		}
	}
	for {
		prefix := []byte(fmt.Sprintf("… %d bytes omitted\n", omitted))
		if max > 0 && len(prefix) >= max {
			return prefix[:max], omitted
		}
		room := len(body)
		if max > 0 {
			room = max - len(prefix)
		}
		if len(body) <= room {
			out := make([]byte, 0, len(prefix)+len(body))
			out = append(out, prefix...)
			out = append(out, body...)
			return out, omitted
		}
		drop := len(body) - room
		omitted += drop
		body = trimUTF8Front(body[drop:])
	}
}

func trimUTF8Front(b []byte) []byte {
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return b
}

// Tail is the snapshot body for a text stream: the newest bytes that fit
// in one ntfy message.
func Tail(content []byte, max int) ([]byte, int) {
	if len(content) == 0 {
		return []byte("(no output yet)\n"), 0
	}
	b := NewBatch(ModeAppend, max)
	b.Append(content)
	body, omitted, ok := b.Pending()
	if !ok {
		return []byte("(no output yet)\n"), 0
	}
	return body, omitted
}
