package share

import (
	"bytes"
	"testing"
)

func TestSealHidesPlaintextAndOpens(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := Seal(key, "stgabc", Out{Title: "build", Body: []byte("hello secret\n"), Markdown: true})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(wire, []byte("hello")) || bytes.Contains(wire, []byte("build")) || bytes.Contains(wire, []byte("secret")) {
		t.Fatalf("plaintext leaked: %s", wire)
	}
	if !bytes.HasPrefix(wire, []byte(wirePrefix)) {
		t.Fatalf("wire %q", wire[:min(12, len(wire))])
	}
	env, err := Open(key, "stgabc", wire)
	if err != nil {
		t.Fatal(err)
	}
	if env.Title != "build" || env.Body != "hello secret\n" || !env.MD {
		t.Fatalf("env %+v", env)
	}
}

func TestOpenRejectsWrongTopicOrKey(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := Seal(key, "stgabc", Out{Body: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(key, "stgother", wire); err == nil {
		t.Fatal("expected topic mismatch to fail")
	}
	if _, err := Open(other, "stgabc", wire); err == nil {
		t.Fatal("expected wrong key to fail")
	}
}
