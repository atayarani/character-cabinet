package main

import (
	"path/filepath"
	"testing"
)

func TestAppDirectory(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	custom := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	for _, tc := range []struct {
		name, variable, value, fallback, override, want string
	}{
		{"default data", "XDG_DATA_HOME", "", ".local/share", "", filepath.Join(home, ".local", "share", "character-card-manager")},
		{"default config", "XDG_CONFIG_HOME", "", ".config", "", filepath.Join(home, ".config", "character-card-manager")},
		{"custom XDG base", "XDG_CONFIG_HOME", xdg, ".config", "", filepath.Join(xdg, "character-card-manager")},
		{"relative XDG ignored", "XDG_DATA_HOME", "relative-data", ".local/share", "", filepath.Join(home, ".local", "share", "character-card-manager")},
		{"explicit flag wins", "XDG_DATA_HOME", xdg, ".local/share", custom, custom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.variable, tc.value)
			got, err := appDirectory(tc.override, tc.variable, tc.fallback)
			if err != nil || got != tc.want {
				t.Fatalf("appDirectory() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
