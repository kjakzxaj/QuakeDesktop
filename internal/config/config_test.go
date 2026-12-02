package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadAndPermissions(t *testing.T) {
	dir := t.TempDir()
	store, err := NewAt(filepath.Join(dir, "QuakeDesktop"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey != "" {
		t.Fatalf("expected empty key, got %q", cfg.APIKey)
	}
	if err := store.SaveKey("  abc-key  "); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey != "abc-key" {
		t.Fatalf("got %q", cfg.APIKey)
	}
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("perm=%o want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm=%o want 0700", dirInfo.Mode().Perm())
	}
	ok, err := store.HasKey()
	if err != nil || !ok {
		t.Fatalf("HasKey=%v %v", ok, err)
	}
	if err := store.ClearKey(); err != nil {
		t.Fatal(err)
	}
	ok, err = store.HasKey()
	if err != nil || ok {
		t.Fatalf("HasKey after clear=%v %v", ok, err)
	}
}

func TestDirOverride(t *testing.T) {
	t.Setenv("QUAKE_DESKTOP_CONFIG_DIR", "/tmp/qd-test")
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if d != "/tmp/qd-test" {
		t.Fatalf("got %s", d)
	}
}
