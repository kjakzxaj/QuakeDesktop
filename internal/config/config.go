package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	DirName  = "QuakeDesktop"
	FileName = "config.json"
)

type File struct {
	APIKey string `json:"api_key"`
}

type Store struct {
	mu   sync.Mutex
	dir  string
	path string
}

func Dir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("QUAKE_DESKTOP_CONFIG_DIR")); override != "" {
		return override, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, DirName), nil
}

func New() (*Store, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	return NewAt(dir)
}

func NewAt(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = restrictPath(dir)
	return &Store{dir: dir, path: filepath.Join(dir, FileName)}, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Load() (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var cfg File
	b, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	return cfg, nil
}

func (s *Store) SaveKey(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key = strings.TrimSpace(key)
	cfg := File{APIKey: key}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	_ = restrictPath(tmp)
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(s.path, 0o600)
	_ = restrictPath(s.path)
	return nil
}

func (s *Store) ClearKey() error {
	return s.SaveKey("")
}

func (s *Store) HasKey() (bool, error) {
	cfg, err := s.Load()
	if err != nil {
		return false, err
	}
	return cfg.APIKey != "", nil
}
