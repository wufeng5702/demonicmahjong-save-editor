package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	backupLimit           = 20
	backupInfix           = ".save-editor."
	legacyBackupTimestamp = "20060102_150405"
	backupTimestamp       = legacyBackupTimestamp + ".000000000"
)

var backupNameSuffix = regexp.MustCompile(`^([0-9]{8}_[0-9]{6}(?:\.[0-9]{9})?)_[0-9a-f]{8}\.bak$`)

type BackupFile struct {
	Name string    `json:"name"`
	Date time.Time `json:"date"`
	Size int64     `json:"size"`

	path   string
	legacy bool
	info   os.FileInfo
}

func listBackups(path string) ([]BackupFile, error) {
	path = BackupBase(path)
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	prefix := strings.ToLower(filepath.Base(path) + backupInfix)
	backups := []BackupFile{}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(strings.ToLower(entry.Name()), prefix)
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		match := backupNameSuffix.FindStringSubmatch(suffix)
		if match == nil {
			continue
		}
		timestamp := match[1]
		date, err := time.ParseInLocation(legacyBackupTimestamp, timestamp, time.Local)
		if err != nil {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		backups = append(backups, BackupFile{
			Name: entry.Name(), Date: date, Size: info.Size(), info: info,
			path: filepath.Join(dir, entry.Name()), legacy: len(timestamp) == len(legacyBackupTimestamp),
		})
	}
	sort.Slice(backups, func(i, j int) bool {
		if backups[i].Date.Equal(backups[j].Date) {
			return backups[i].Name > backups[j].Name
		}
		return backups[i].Date.After(backups[j].Date)
	})
	return backups, nil
}

// RotateBackups runs only after a successful write that created a verified backup.
func RotateBackups(path, newest string) error {
	backups, err := listBackups(path)
	if err != nil {
		return err
	}
	legacyCount := 0
	for _, backup := range backups {
		if backup.legacy {
			legacyCount++
		}
	}
	if legacyCount > backupLimit {
		// Keep existing backlog until manual cleanup is confirmed. Limit new backups in the meantime.
		backups = slices.DeleteFunc(backups, func(backup BackupFile) bool { return backup.legacy })
	}
	if len(backups) <= backupLimit {
		return nil
	}
	index := slices.IndexFunc(backups, func(backup BackupFile) bool { return strings.EqualFold(backup.path, newest) })
	if index < 0 {
		return fmt.Errorf("找不到本次写入前的备份")
	}
	if index >= backupLimit {
		// Always keep this write's backup, even if the system clock was turned back.
		backups[index], backups[backupLimit-1] = backups[backupLimit-1], backups[index]
	}
	_, err = removeBackups(backups[backupLimit:])
	return err
}

type BackupCleanupPlan struct {
	Files       []BackupFile `json:"files"`
	TotalBytes  int64        `json:"totalBytes"`
	Keep        int          `json:"keep"`
	PreviewHash string       `json:"previewHash"`
}

func PlanBackupCleanup(path string) (*BackupCleanupPlan, error) {
	display := path
	path = BackupBase(path)
	backups, err := listBackups(path)
	if err != nil {
		return nil, err
	}
	files := backups[min(len(backups), backupLimit):]
	if !strings.EqualFold(filepath.Base(path), "Game.json") {
		settings, err := listBackups(filepath.Join(filepath.Dir(path), "Game.json"))
		if err != nil {
			return nil, err
		}
		files = append(files, settings...)
	}
	plan := &BackupCleanupPlan{Files: files, Keep: backupLimit}
	var confirmation strings.Builder
	fmt.Fprintf(&confirmation, "%q\n", display)
	for _, file := range files {
		plan.TotalBytes += file.Size
		fmt.Fprintf(&confirmation, "%q %d %d\n", file.Name, file.Size, file.info.ModTime().UnixNano())
	}
	plan.PreviewHash = Hash([]byte(confirmation.String()))
	return plan, nil
}

type BackupCleanupResult struct {
	Removed int    `json:"removed"`
	Warning string `json:"warning,omitempty"`
}

func CleanBackups(path, previewHash string) (*BackupCleanupResult, error) {
	plan, err := PlanBackupCleanup(path)
	if err != nil {
		return nil, err
	}
	if plan.PreviewHash != previewHash {
		return nil, fmt.Errorf("备份列表已变化，请重新预览清理范围")
	}
	removed, err := removeBackups(plan.Files)
	result := &BackupCleanupResult{Removed: removed}
	if err != nil {
		result.Warning = err.Error()
	}
	return result, nil
}

func removeBackups(files []BackupFile) (int, error) {
	removed, failed := 0, 0
	for _, file := range files {
		info, err := os.Lstat(file.path)
		if err == nil {
			if !info.Mode().IsRegular() || !os.SameFile(info, file.info) || info.Size() != file.Size || !info.ModTime().Equal(file.info.ModTime()) {
				failed++
				continue
			}
			err = os.Remove(file.path)
		}
		if err == nil {
			removed++
		} else if !errors.Is(err, os.ErrNotExist) {
			failed++
		}
	}
	if failed != 0 {
		return removed, fmt.Errorf("%d 份备份已变化或无法删除，请刷新后重试", failed)
	}
	return removed, nil
}
