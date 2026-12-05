package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wufeng5702/demonicmahjong-save-editor/internal/editor"
)

const switchSlotFixture = `{"Version":9,"Coin":100.0,"Hp":3,"HpMax":3,"AccHpLost":0,
"InitSwapPaiTotal":6,"SwapPaiTurnTotal":5,"HuPaiSlotsCount":5,"LingYongSlotNum":5,"XiaoChouRepositorySlot":4,
"AllXcp":[],"AllXcpRepository":[],"Xcp":{},"RelicList":[],"WorkbenchPaiMianBindList":[]}`

func TestSwitchSaveSyncsOnlyTheDetectedGameSlot(t *testing.T) {
	dir, externalDir := t.TempDir(), t.TempDir()
	game := filepath.Join(dir, "Game.json")
	slot := filepath.Join(dir, "Slot2.json")
	firstSlot := filepath.Join(dir, "Slot0.json")
	externalSlot := filepath.Join(externalDir, "Slot1.json")
	externalGame := filepath.Join(externalDir, "Game.json")
	historicalBackup := game + ".save-editor.20261128_123456_abcdef01.bak"
	original := []byte("\xef\xbb\xbf{\r\n  \"SaverSlotIndex\" : 0,\r\n  \"Language\":\"简体中文\", \"future\":79228162514264337593543950335.0,\r\n  \"nested\":{\"SaverSlotIndex\":0}\r\n}\r\n")
	for _, path := range []string{slot, firstSlot, externalSlot} {
		if err := os.WriteFile(path, []byte(switchSlotFixture), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{game, externalGame, historicalBackup} {
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	assertBytes := func(path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("unexpected bytes in %s: %q (%v)", filepath.Base(path), got, err)
		}
	}
	noWrite := func() (bool, error) {
		t.Error("editor-only operation attempted to sync the game")
		return true, nil
	}
	s := &Service{saveDir: dir}
	if _, err := s.Load(slot); err != nil {
		t.Fatal(err)
	}
	assertBytes(game, original)
	for _, readOnly := range []bool{false, true} {
		service := &Service{saveDir: dir, readOnly: readOnly}
		path := externalSlot
		if readOnly {
			path = slot
		}
		result, err := service.switchSave(path, noWrite)
		if err != nil || result.Save.Path != path || result.GameSlot != nil || result.SyncWarning != "" {
			t.Fatalf("editor-only selection failed: %+v (%v)", result, err)
		}
	}
	assertBytes(game, original)
	assertBytes(externalGame, original)

	busy, err := s.switchSave(slot, func() (bool, error) { return true, nil })
	if err != nil || busy.Save.Path != slot || busy.GameSlot != nil || !strings.Contains(busy.SyncWarning, "游戏仍在运行") {
		t.Fatalf("selection while the game is running: %+v (%v)", busy, err)
	}
	assertBytes(game, original)
	closed := func() (bool, error) { return false, nil }
	want := bytes.Replace(original, []byte(`"SaverSlotIndex" : 0`), []byte(`"SaverSlotIndex" : 2`), 1)
	for range 2 {
		result, err := s.switchSave(slot, closed)
		if err != nil || result.Save.Path != slot || result.GameSlot == nil || *result.GameSlot != 2 || result.SyncWarning != "" {
			t.Fatalf("sync failed: %+v (%v)", result, err)
		}
		assertBytes(game, want)
	}
	backups, err := filepath.Glob(game + ".save-editor.*.bak")
	if err != nil || len(backups) != 1 || backups[0] != historicalBackup {
		t.Fatalf("slot sync should leave only the historical backup: %v (%v)", backups, err)
	}
	assertBytes(backups[0], original)
	assertBytes(slot, []byte(switchSlotFixture))
	assertBytes(firstSlot, []byte(switchSlotFixture))
	assertBytes(externalGame, original)
	result, err := s.switchSave(firstSlot, closed)
	if err != nil || result.GameSlot == nil || *result.GameSlot != 0 {
		t.Fatalf("sync back to the first slot failed: %+v (%v)", result, err)
	}
	assertBytes(game, original)
}

func TestSwitchSaveWithMissingSlotDoesNotChangeGame(t *testing.T) {
	dir := t.TempDir()
	game := filepath.Join(dir, "Game.json")
	original := []byte(`{"SaverSlotIndex":0}`)
	if err := os.WriteFile(game, original, 0600); err != nil {
		t.Fatal(err)
	}
	s := &Service{saveDir: dir}
	if _, err := s.switchSave(filepath.Join(dir, "Slot1.json"), func() (bool, error) { return false, nil }); err == nil {
		t.Fatal("a missing slot should fail before syncing the game")
	}
	if got, err := os.ReadFile(game); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("Game.json changed despite the missing slot: %q (%v)", got, err)
	}
}

func TestFinishWriteOnlyRotatesAfterSuccessfulChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Slot0.json")
	original := []byte(switchSlotFixture)
	updated := bytes.Replace(original, []byte(`"Coin":100.0`), []byte(`"Coin":200.0`), 1)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 25, 12, 0, 0, 0, time.Local)
	for i := range 20 {
		name := fmt.Sprintf("%s.save-editor.%s_%08x.bak", path, start.Add(time.Duration(i)*time.Second).Format("20060102_150405.000000000"), i)
		if err := os.WriteFile(name, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	checks := 0
	_, err := editor.AtomicSave(path, editor.Hash(original), updated, func() (bool, error) { checks++; return checks > 1, nil })
	if err == nil {
		t.Fatal("write unexpectedly succeeded after the game started")
	}
	assertCount := func(want int) {
		t.Helper()
		paths, err := (&Service{}).Backups(path)
		if err != nil || len(paths) != want {
			t.Fatalf("expected %d backups, got %d (%v)", want, len(paths), err)
		}
	}
	assertCount(21) // Preserve the recovery point from the aborted write.
	closed := func() (bool, error) { return false, nil }
	backup, err := editor.AtomicSave(path, editor.Hash(original), original, closed)
	if err != nil || backup != "" {
		t.Fatalf("no-op write created a backup: %q (%v)", backup, err)
	}
	if _, err := finishWrite(path, backup); err != nil {
		t.Fatal(err)
	}
	assertCount(21)
	backup, err = editor.AtomicSave(path, editor.Hash(original), updated, closed)
	if err != nil {
		t.Fatal(err)
	}
	result, err := finishWrite(path, backup)
	if err != nil || result.BackupWarning != "" || result.Save.Fields["Coin"] != "200.0" {
		t.Fatalf("save/rotation failed: %+v (%v)", result, err)
	}
	assertCount(20)
}
