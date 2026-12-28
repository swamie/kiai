package osudir

import (
	"encoding/json"
	"os"
	"path/filepath"

	"kiai/core"
)

func defaults() core.Settings {
	return core.Settings{Parallel: 6, NoVideo: true}
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Kiai", "config.json"), nil
}

// LoadConfig reads the settings. Anything missing or invalid gets its default.
func LoadConfig() core.Settings {
	s := defaults()
	if path, err := configPath(); err == nil {
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &s) != nil {
			s = defaults()
		}
	}
	if s.SongsDir == "" {
		s.SongsDir = DetectSongs()
	}
	if s.SongsDir == "" {
		s.SongsDir = Fallback()
	}
	s.Parallel = min(max(s.Parallel, 1), 16)
	return s
}

// SaveConfig replaces the settings file in one step.
func SaveConfig(s core.Settings) error {
	s.Parallel = min(max(s.Parallel, 1), 16)
	path, err := configPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
