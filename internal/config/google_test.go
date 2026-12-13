package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGoogleFileRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENT_STAGE_HOME", home)
	t.Setenv("STAGE_GOOGLE_CLIENT_ID", "")
	t.Setenv("STAGE_GOOGLE_CLIENT_SECRET", "")
	if _, err := LoadGoogle(); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
	cfg := GoogleFile{RefreshToken: "refresh", FolderID: "folder", Email: "a@b.c"}
	if err := SaveGoogle(cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(GooglePath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
	got, err := LoadGoogle()
	if err != nil {
		t.Fatal(err)
	}
	if got != cfg {
		t.Fatalf("got %+v", got)
	}
	if err := os.WriteFile(GoogleClientPath(), []byte(`{"client_id":"file-id","client_secret":"file-secret"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STAGE_GOOGLE_CLIENT_ID", "env-id")
	creds, err := LoadGoogleClient()
	if err != nil {
		t.Fatal(err)
	}
	if creds.ClientID != "env-id" || creds.ClientSecret != "file-secret" {
		t.Fatalf("creds %+v", creds)
	}
	if err := DeleteGoogle(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "google.json")); !os.IsNotExist(err) {
		t.Fatalf("still present: %v", err)
	}
}
