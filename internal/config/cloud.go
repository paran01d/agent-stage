package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// CloudFile is the local pump config. It lives only on the laptop.
type CloudFile struct {
	URL     string `json:"url"`
	Token   string `json:"token"`
	Machine string `json:"machine"`
}

func CloudPath() string {
	return filepath.Join(Home(), "cloud.json")
}

func LoadCloud() (CloudFile, error) {
	b, err := os.ReadFile(CloudPath())
	if err != nil {
		return CloudFile{}, err
	}
	var cfg CloudFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		return CloudFile{}, err
	}
	return cfg, nil
}

func SaveCloud(cfg CloudFile) error {
	if err := os.MkdirAll(Home(), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(CloudPath(), b, 0o600)
}

func DeleteCloud() error {
	err := os.Remove(CloudPath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// DataDir is where the cloud board keeps its on-disk copy between GCS flushes.
// The local daemon keeps using StreamsDir.
func DataDir() string {
	if d := os.Getenv("STAGE_DATA_DIR"); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), AppName, "board")
}
