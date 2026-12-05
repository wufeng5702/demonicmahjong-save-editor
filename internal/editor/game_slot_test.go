package editor

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestGameSlotIndexUsesOfficialFilenames(t *testing.T) {
	for name, want := range map[string]int{"Slot0.json": 0, "Slot1.json": 1, "sLoT2.JsOn": 2} {
		got, ok := GameSlotIndex(filepath.Join("remote", name))
		if !ok || got != want {
			t.Errorf("%s: got %d, %t; want %d", name, got, ok, want)
		}
	}
	for _, name := range []string{"Slot3.json", "Slot01.json", "Slot0 copy.json", "Game.json"} {
		if _, ok := GameSlotIndex(name); ok {
			t.Errorf("accepted %s as an official slot", name)
		}
	}
}

func TestSyncGameSlotRejectsMissingAndMalformedSettings(t *testing.T) {
	for name, contents := range map[string]string{
		"missing file":  "",
		"missing index": `{"Language":"en"}`,
		"string index":  `{"SaverSlotIndex":"0"}`,
		"null index":    `{"SaverSlotIndex":null}`,
		"duplicate":     `{"SaverSlotIndex":0,"SaverSlotIndex":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			game := filepath.Join(dir, "Game.json")
			if contents != "" {
				if err := os.WriteFile(game, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := SyncGameSlot(filepath.Join(dir, "Slot1.json"), func() (bool, error) { return false, nil }); err == nil {
				t.Fatal("invalid or missing Game.json was accepted")
			}
			got, err := os.ReadFile(game)
			if contents == "" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("missing Game.json should not be created: %v", err)
				}
			} else if err != nil || string(got) != contents {
				t.Fatalf("invalid Game.json changed: %q (%v)", got, err)
			}
		})
	}
}
