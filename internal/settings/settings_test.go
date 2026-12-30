package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreMissingFileReturnsDefault(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "settings.json"))
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got != Default() {
		t.Fatalf("Load() = %+v, want %+v", got, Default())
	}
	if got.AutoCloseEnabled || got.IdleCloseMinutes != 5 || got.IdleDuration() != 5*time.Minute {
		t.Fatalf("unexpected default settings: %+v", got)
	}
}

func TestStoreSaveAndReloadPreservesIntervalWhenDisabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	store := NewStore(path)

	want := Settings{AutoCloseEnabled: true, IdleCloseMinutes: 15}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{\n  \"auto_close_enabled\": true,\n  \"idle_close_minutes\": 15\n}\n" {
		t.Fatalf("settings format = %q, %v", data, err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got != want {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}

	disabled := Settings{AutoCloseEnabled: false, IdleCloseMinutes: 15}
	if err := store.Save(disabled); err != nil {
		t.Fatalf("Save(disabled) error = %v", err)
	}
	got, err = store.Load()
	if err != nil {
		t.Fatalf("Load() after disable error = %v", err)
	}
	if got != disabled {
		t.Fatalf("Load() after disable = %+v, want %+v", got, disabled)
	}
}

func TestStoreNormalizesOutOfRangeAndMalformedJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store := NewStore(path)

	if err := os.WriteFile(path, []byte(`{"auto_close_enabled":true,"idle_close_minutes":9999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load(high) error = %v", err)
	}
	if got.IdleCloseMinutes != MaxIdleCloseMinutes {
		t.Fatalf("IdleCloseMinutes = %d, want %d", got.IdleCloseMinutes, MaxIdleCloseMinutes)
	}

	if err := os.WriteFile(path, []byte(`{"auto_close_enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load()
	if err != nil {
		t.Fatalf("Load(missing minutes) error = %v", err)
	}
	if got.IdleCloseMinutes != DefaultIdleCloseMinutes {
		t.Fatalf("IdleCloseMinutes = %d, want %d", got.IdleCloseMinutes, DefaultIdleCloseMinutes)
	}

	if err := os.WriteFile(path, []byte(`{invalid`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load()
	if err == nil {
		t.Fatal("Load(malformed) error = nil, want error")
	}
	if got != Default() {
		t.Fatalf("Load(malformed) = %+v, want %+v", got, Default())
	}
}

func TestClampMinutes(t *testing.T) {
	for _, tc := range []struct {
		in, want int
	}{
		{-10, 1},
		{0, 1},
		{1, 1},
		{5, 5},
		{1440, 1440},
		{5000, 1440},
	} {
		if got := ClampMinutes(tc.in); got != tc.want {
			t.Errorf("ClampMinutes(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestStoreRejectsNullAndDistinguishesMissingMinutesFromExplicitEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	store := NewStore(path)
	if err := os.WriteFile(path, []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Load(); err == nil || got != Default() {
		t.Error("null is not a settings object", got, err)
	}
	for _, n := range []int{-1, 0} {
		got := Settings{IdleCloseMinutes: n}.Normalize()
		if got.IdleCloseMinutes != DefaultIdleCloseMinutes || ClampMinutes(n) != MinIdleCloseMinutes {
			t.Fatal("missing or nonpositive stored values must default, explicit edits clamp", n, got)
		}
	}
}
