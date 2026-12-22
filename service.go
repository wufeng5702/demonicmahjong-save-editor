package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wufeng5702/demonicmahjong-save-editor/internal/editor"
	"golang.org/x/sys/windows/registry"
)

type Service struct {
	app      *application.App
	catalog  *editor.Catalog
	dataPath string
	icons    string
	saveDir  string
	readOnly bool
	client   *http.Client
	cache    string
	source   string
	mu       sync.Mutex
}

type Bootstrap struct {
	DataPath  string                   `json:"dataPath"`
	Saves     []string                 `json:"saves"`
	Catalog   map[string][]editor.Item `json:"catalog"`
	Tiles     []editor.TileDefinition  `json:"tiles"`
	Fields    []editor.Field           `json:"fields"`
	Running   bool                     `json:"running"`
	ReadOnly  bool                     `json:"readOnly"`
	SlotRules map[int]int              `json:"slotRules"`
	Source    string                   `json:"source"`
	Version   string                   `json:"dataVersion"`
}

func (s *Service) Bootstrap() (*Bootstrap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	running, err := editor.GameRunning()
	if err != nil {
		return nil, err
	}
	rules := map[int]int{}
	for id := range s.catalog.Relics {
		if delta := s.catalog.SlotDelta(id); delta != 0 {
			rules[id] = delta
		}
	}
	return &Bootstrap{
		DataPath: s.dataPath, Saves: s.detectSaves(), Fields: editor.Fields,
		Catalog: map[string][]editor.Item{
			"lingyong": editor.SortedItems(s.catalog.Lingyong), "relics": editor.SortedItems(s.catalog.Relics),
			"pailing": editor.SortedItems(s.catalog.Pailing), "baopai": editor.SortedItems(s.catalog.Baopai),
		},
		Tiles: editor.CanonicalTiles(), Running: running, ReadOnly: s.readOnly,
		SlotRules: rules, Source: s.source, Version: s.catalog.Version,
	}, nil
}

func (s *Service) Load(path string) (*editor.Snapshot, error) { return editor.Load(path) }

type SwitchSaveResult struct {
	Save        *editor.Snapshot `json:"save"`
	GameSlot    *int             `json:"gameSlot,omitempty"`
	SyncWarning string           `json:"syncWarning,omitempty"`
}

func (s *Service) SwitchSave(path string) (*SwitchSaveResult, error) {
	return s.switchSave(path, editor.GameRunning)
}

func (s *Service) switchSave(path string, checkGame func() (bool, error)) (*SwitchSaveResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot, err := s.Load(path)
	if err != nil {
		return nil, err
	}
	result := &SwitchSaveResult{Save: snapshot}
	index, ok := editor.GameSlotIndex(snapshot.Path)
	if s.readOnly || !ok || !slices.ContainsFunc(s.detectSaves(), func(candidate string) bool {
		absolute, err := filepath.Abs(candidate)
		return err == nil && strings.EqualFold(absolute, snapshot.Path)
	}) {
		return result, nil
	}
	if err = editor.SyncGameSlot(snapshot.Path, checkGame); err != nil {
		result.SyncWarning = err.Error()
	} else {
		result.GameSlot = &index
	}
	return result, nil
}

func (s *Service) ChooseSave() (string, error) {
	if s.app == nil {
		return "", fmt.Errorf("浏览器预览模式请直接输入文件路径")
	}
	return s.app.Dialog.OpenFile().SetTitle("选择《我在地府打麻将》存档").AddFilter("JSON 存档", "*.json").AddFilter("Epic 存档", "*.db").PromptForSingleSelection()
}

func (s *Service) Preview(request editor.Request) (*editor.Preview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, raw, err := editor.Read(request.Path)
	if err != nil {
		return nil, err
	}
	_, preview, err := editor.Build(raw, request, s.catalog)
	return preview, err
}

type SaveResult struct {
	Backup        string           `json:"backup"`
	Save          *editor.Snapshot `json:"save"`
	BackupWarning string           `json:"backupWarning,omitempty"`
}

func (s *Service) Save(request editor.Request) (*SaveResult, error) {
	if s.readOnly {
		return nil, fmt.Errorf("当前为只读预览模式，不写入存档")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path, raw, err := editor.Read(request.Path)
	if err != nil {
		return nil, err
	}
	updated, preview, err := editor.Build(raw, request, s.catalog)
	if err != nil {
		return nil, err
	}
	if preview.PreviewHash != request.PreviewHash {
		return nil, fmt.Errorf("修改内容与预览不一致，请重新预览")
	}
	backup, err := editor.AtomicSave(path, request.Hash, updated, editor.GameRunning)
	if err != nil {
		return nil, err
	}
	return finishWrite(path, backup)
}

func finishWrite(path, backup string) (*SaveResult, error) {
	loaded, err := editor.Load(path)
	if err != nil {
		return nil, err
	}
	result := &SaveResult{Backup: backup, Save: loaded}
	if backup != "" {
		if err := editor.RotateBackups(path, backup); err != nil {
			result.BackupWarning = "备份轮转未完成：" + err.Error()
		}
	}
	return result, nil
}

func (s *Service) Backups(path string) ([]string, error) {
	path, _, err := editor.Read(path)
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(editor.BackupBase(path) + ".save-editor.*.bak")
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	if files == nil {
		files = []string{}
	}
	return files, err
}

func (s *Service) PreviewBackupCleanup(path string) (*editor.BackupCleanupPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, _, err := editor.Read(path)
	if err != nil {
		return nil, err
	}
	return editor.PlanBackupCleanup(path)
}

func (s *Service) CleanBackups(path, previewHash string) (*editor.BackupCleanupResult, error) {
	if s.readOnly {
		return nil, fmt.Errorf("只读模式不能清理备份")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path, _, err := editor.Read(path)
	if err != nil {
		return nil, err
	}
	return editor.CleanBackups(path, previewHash)
}

func (s *Service) Restore(path, hash, backup string) (*SaveResult, error) {
	if s.readOnly {
		return nil, fmt.Errorf("只读模式不能恢复备份")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path, _, err := editor.Read(path)
	if err != nil {
		return nil, err
	}
	backup, err = filepath.Abs(backup)
	base := editor.BackupBase(path)
	if err != nil || !strings.EqualFold(filepath.Dir(backup), filepath.Dir(base)) ||
		!strings.HasPrefix(strings.ToLower(filepath.Base(backup)), strings.ToLower(filepath.Base(base)+".save-editor.")) || filepath.Ext(backup) != ".bak" {
		return nil, fmt.Errorf("只能恢复当前存档由本修改器创建的备份")
	}
	info, err := os.Stat(backup)
	if err != nil || info.Size() > editor.MaxSize {
		return nil, fmt.Errorf("备份不存在或过大")
	}
	raw, err := os.ReadFile(backup)
	if err != nil {
		return nil, err
	}
	newBackup, err := editor.AtomicSave(path, hash, raw, editor.GameRunning)
	if err != nil {
		return nil, err
	}
	return finishWrite(path, newBackup)
}

func (s *Service) detectSaves() []string {
	if s.saveDir != "" {
		paths, _ := filepath.Glob(filepath.Join(s.saveDir, "Slot*.json"))
		if paths == nil {
			paths = []string{}
		}
		return append(paths, databaseSaves(filepath.Join(s.saveDir, "game.db"))...)
	}
	roots := []string{}
	for _, entry := range []struct {
		hive        registry.Key
		path, value string
	}{
		{registry.CURRENT_USER, `Software\Valve\Steam`, "SteamPath"},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, "InstallPath"},
		{registry.LOCAL_MACHINE, `SOFTWARE\Valve\Steam`, "InstallPath"},
	} {
		key, err := registry.OpenKey(entry.hive, entry.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		value, _, err := key.GetStringValue(entry.value)
		key.Close()
		if err == nil && value != "" {
			roots = append(roots, value)
		}
	}
	for _, name := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if base := os.Getenv(name); base != "" {
			roots = append(roots, filepath.Join(base, "Steam"))
		}
	}
	seen := map[string]bool{}
	result := []string{}
	add := func(path string) {
		path, _ = filepath.Abs(path)
		if !seen[strings.ToLower(path)] {
			result = append(result, path)
			seen[strings.ToLower(path)] = true
		}
	}
	pattern := regexp.MustCompile(`^Slot\d+\.json$`)
	for _, root := range roots {
		paths, _ := filepath.Glob(filepath.Join(root, "userdata", "*", "3444020", "remote", "Slot*.json"))
		for _, path := range paths {
			if pattern.MatchString(filepath.Base(path)) {
				add(path)
			}
		}
	}
	for _, path := range databaseSaves(epicSavePath()) {
		add(path)
	}
	sort.Strings(result)
	return result
}

// epicSavePath derives the Unity persistent-data path instead of hardcoding a user profile.
func epicSavePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "AppData", "LocalLow", "Boxed Lightning Games", "Demonic Mahjong", "game.db")
}

func databaseSaves(path string) []string {
	saves, err := editor.DBSaves(path)
	if err != nil {
		return nil
	}
	result := make([]string, 0, len(saves))
	for _, save := range saves {
		result = append(result, editor.DBLocator(path, save.Slot, save.Account))
	}
	return result
}
