package omacove

import (
	"os"
	"path/filepath"
	"testing"
)

// OmaCove takes over ~/.config/omamac, its folder while it was called OmaMac.
func TestMigrateConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldDir := filepath.Join(home, ".config", "omamac")
	if err := os.MkdirAll(filepath.Join(oldDir, "panels"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(oldDir, "panels")
	if err := SaveConfig(filepath.Join(oldDir, "config.json"), cfg); err != nil {
		t.Fatal(err)
	}

	MigrateConfigDir()
	newDir := filepath.Join(home, ".config", "omacove")
	if fi, err := os.Lstat(newDir); err != nil || !fi.IsDir() {
		t.Fatalf("~/.config/omacove is not a folder: %v", err)
	}
	if target, err := os.Readlink(oldDir); err != nil || target != newDir {
		t.Fatalf("~/.config/omamac should link to the new folder, got %q, %v", target, err)
	}
	got, err := LoadConfig(DefaultConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(newDir, "panels"); got.PanelsDir != want {
		t.Fatalf("PanelsDir = %q, want %q", got.PanelsDir, want)
	}

	MigrateConfigDir() // a second start changes nothing
	if _, err := os.Readlink(oldDir); err != nil {
		t.Fatalf("the link went away: %v", err)
	}
}
