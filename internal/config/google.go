package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// GoogleFile is this machine's Drive link. It lives only on the laptop.
type GoogleFile struct {
	RefreshToken string `json:"refresh_token"`
	FolderID     string `json:"folder_id"`
	Email        string `json:"email"`
}

// GoogleClientFile is the Desktop OAuth client. It is not committed.
type GoogleClientFile struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

func GooglePath() string {
	return filepath.Join(Home(), "google.json")
}

func GoogleClientPath() string {
	return filepath.Join(Home(), "google-client.json")
}

func ArchivePath() string {
	return filepath.Join(Home(), "archive.json")
}

func LoadGoogle() (GoogleFile, error) {
	b, err := os.ReadFile(GooglePath())
	if err != nil {
		return GoogleFile{}, err
	}
	var cfg GoogleFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		return GoogleFile{}, err
	}
	return cfg, nil
}

func SaveGoogle(cfg GoogleFile) error {
	return writePrivate(GooglePath(), cfg)
}

func DeleteGoogle() error {
	err := os.Remove(GooglePath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// LoadGoogleClient reads the OAuth client id and secret.
// STAGE_GOOGLE_CLIENT_ID and STAGE_GOOGLE_CLIENT_SECRET win over the file.
// A missing file with no env is an empty client, not an error.
func LoadGoogleClient() (GoogleClientFile, error) {
	cfg := GoogleClientFile{
		ClientID:     os.Getenv("STAGE_GOOGLE_CLIENT_ID"),
		ClientSecret: os.Getenv("STAGE_GOOGLE_CLIENT_SECRET"),
	}
	b, err := os.ReadFile(GoogleClientPath())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if len(b) == 0 {
		return cfg, nil
	}
	var file GoogleClientFile
	if err := json.Unmarshal(b, &file); err != nil {
		return cfg, err
	}
	if cfg.ClientID == "" {
		cfg.ClientID = file.ClientID
	}
	if cfg.ClientSecret == "" {
		cfg.ClientSecret = file.ClientSecret
	}
	return cfg, nil
}

func writePrivate(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return nil
}

// Linked reports whether a refresh token is stored.
func (g GoogleFile) Linked() bool {
	return g.RefreshToken != ""
}

// ErrGoogleClient is returned when login has no OAuth client configured.
var ErrGoogleClient = errors.New("set STAGE_GOOGLE_CLIENT_ID and STAGE_GOOGLE_CLIENT_SECRET, or write ~/.agent-stage/google-client.json")
