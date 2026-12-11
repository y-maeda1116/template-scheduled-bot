package state

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestLoadMissingFileIsFresh(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Fresh() || s.Dirty() || len(s.Seen) != 0 {
		t.Fatalf("state = %+v", s)
	}
}

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "state.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Add("a")
	s.Add("b")
	s.Add("a") // 重複は増えない
	if !s.Dirty() {
		t.Fatal("want dirty")
	}
	now := time.Date(2026, 12, 11, 1, 2, 3, 999, time.UTC)
	if err := s.Save(path, now); err != nil {
		t.Fatal(err)
	}
	if s.Dirty() || s.Fresh() {
		t.Fatal("saved state must be clean")
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Fresh() || !loaded.Has("a") || !loaded.Has("b") || loaded.Has("c") || len(loaded.Seen) != 2 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if !loaded.UpdatedAt.Equal(time.Date(2026, 12, 11, 1, 2, 3, 0, time.UTC)) {
		t.Errorf("UpdatedAt = %v", loaded.UpdatedAt)
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestSaveEmptyStateWritesEmptyArray(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(path, time.Now()); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Fresh() || loaded.Seen == nil {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestLoadRejectsBrokenFile(t *testing.T) {
	tests := map[string]string{
		"broken json":     `{"version": 1, "seen": [`,
		"unknown version": `{"version": 99, "seen": []}`,
		"empty file":      ``,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestAddForgetsOldestBeyondLimit(t *testing.T) {
	s := &State{Version: currentVersion}
	for i := range maxSeen + 10 {
		s.Add(strconv.Itoa(i))
	}
	if len(s.Seen) != maxSeen {
		t.Fatalf("len = %d", len(s.Seen))
	}
	if s.Has("9") || !s.Has("10") || !s.Has(strconv.Itoa(maxSeen+9)) {
		t.Error("oldest entries should be forgotten first")
	}
}
