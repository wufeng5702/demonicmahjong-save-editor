package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func seedBackups(t *testing.T, path, layout string, start time.Time, count int) []string {
	t.Helper()
	paths := make([]string, count)
	for i := range paths {
		paths[i] = fmt.Sprintf("%s%s%s_%08x.bak", path, backupInfix, start.Add(time.Duration(i)*time.Second).Format(layout), i)
		if err := os.WriteFile(paths[i], []byte("backup"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func TestRotateBackupsKeepsTwentyAndPreservesTheCurrentBackup(t *testing.T) {
	dir := t.TempDir()
	slot := filepath.Join(dir, "Slot0.json")
	start := time.Date(2030, 1, 2, 3, 4, 5, 0, time.Local)
	old := seedBackups(t, slot, legacyBackupTimestamp, start, backupLimit)
	newest := seedBackups(t, slot, backupTimestamp, start.Add(-time.Hour), 1)[0]
	other := seedBackups(t, filepath.Join(dir, "Slot1.json"), legacyBackupTimestamp, start, 1)[0]
	settings := seedBackups(t, filepath.Join(dir, "Game.json"), legacyBackupTimestamp, start, 1)[0]
	if err := RotateBackups(slot, newest); err != nil {
		t.Fatal(err)
	}
	backups, err := listBackups(slot)
	if err != nil || len(backups) != backupLimit || slices.ContainsFunc(backups, func(file BackupFile) bool { return file.path == old[0] }) ||
		!slices.ContainsFunc(backups, func(file BackupFile) bool { return file.path == newest }) {
		t.Fatalf("backup rotation did not preserve the current backup or drop the oldest: %v (%v)", backups, err)
	}
	for _, path := range []string{other, settings} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("rotating %s affected %s: %v", slot, path, err)
		}
	}
}

func TestLegacyBacklogRequiresConfirmedCleanup(t *testing.T) {
	dir := t.TempDir()
	slot := filepath.Join(dir, "Slot0.json")
	settings := filepath.Join(dir, "Game.json")
	start := time.Date(2026, 11, 25, 3, 4, 5, 0, time.Local)
	legacy := seedBackups(t, slot, legacyBackupTimestamp, start, backupLimit+3)
	created := seedBackups(t, slot, backupTimestamp, start.Add(time.Hour), backupLimit+1)
	gameBackups := seedBackups(t, settings, legacyBackupTimestamp, start, 2)
	other := seedBackups(t, filepath.Join(dir, "Slot1.json"), legacyBackupTimestamp, start, 1)[0]
	outside := filepath.Join(t.TempDir(), filepath.Base(legacy[0]))
	manual := slot + ".save-editor.keep.bak"
	for _, path := range []string{slot, settings, outside, manual} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	misnamedDirectory := slot + ".save-editor.20261125_030405_000000ab.bak"
	if err := os.Mkdir(misnamedDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := RotateBackups(slot, created[len(created)-1]); err != nil {
		t.Fatal(err)
	}
	backups, err := listBackups(slot)
	if err != nil || len(backups) != len(legacy)+backupLimit || slices.ContainsFunc(backups, func(file BackupFile) bool { return file.path == created[0] }) {
		t.Fatalf("backlog was pruned before confirmation or new backups were not capped: %d (%v)", len(backups), err)
	}
	plan, err := PlanBackupCleanup(slot)
	count := len(legacy) + len(gameBackups)
	if err != nil || len(plan.Files) != count || plan.TotalBytes != int64(len("backup")*count) || plan.Keep != backupLimit {
		t.Fatalf("unexpected cleanup preview: %+v (%v)", plan, err)
	}
	for _, file := range plan.Files {
		if _, err := os.Stat(file.path); err != nil {
			t.Fatalf("preview altered %s: %v", file.Name, err)
		}
	}
	if err := os.WriteFile(legacy[0], []byte("changed since preview"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanBackups(slot, plan.PreviewHash); err == nil {
		t.Fatal("stale cleanup was accepted")
	}
	for _, file := range plan.Files {
		if _, err := os.Stat(file.path); err != nil {
			t.Fatalf("stale cleanup removed %s: %v", file.Name, err)
		}
	}
	plan, err = PlanBackupCleanup(slot)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CleanBackups(slot, plan.PreviewHash)
	if err != nil || result.Removed != count || result.Warning != "" {
		t.Fatalf("confirmed cleanup failed: %+v (%v)", result, err)
	}
	for _, file := range plan.Files {
		if _, err := os.Stat(file.path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("confirmed cleanup left %s: %v", file.Name, err)
		}
	}
	for _, path := range []string{slot, settings, other, outside, manual, misnamedDirectory} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("cleanup affected an unrelated entry %s: %v", path, err)
		}
	}
	backups, err = listBackups(slot)
	if err != nil || len(backups) != backupLimit {
		t.Fatalf("expected exactly %d backups after confirmation: %v (%v)", backupLimit, backups, err)
	}
}
