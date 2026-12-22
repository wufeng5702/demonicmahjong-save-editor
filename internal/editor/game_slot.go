package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

const gameSlotKey = "SaverSlotIndex"

var gameSlotName = regexp.MustCompile(`(?i)^Slot([0-2])\.json$`)

func GameSlotIndex(path string) (int, bool) {
	if source, ok, err := parseDBPath(path); ok && err == nil && source.Selected {
		return source.Slot, true
	}
	match := gameSlotName.FindStringSubmatch(filepath.Base(path))
	if match == nil {
		return 0, false
	}
	return int(match[1][0] - '0'), true
}

// SyncGameSlot writes the selected slot number to its sibling Game.json or
// to the config row of the Epic database.
func SyncGameSlot(slotPath string, checkGame func() (bool, error)) error {
	if source, ok, err := parseDBPath(slotPath); ok {
		if err != nil {
			return err
		}
		return syncDBSlot(source, checkGame)
	}
	index, ok := GameSlotIndex(slotPath)
	if !ok {
		return fmt.Errorf("只能同步 Slot0.json 至 Slot2.json")
	}
	path, raw, err := readJSONFile(filepath.Join(filepath.Dir(slotPath), "Game.json"))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("存档目录缺少 Game.json")
	}
	if err != nil {
		return err
	}
	doc, err := parse(raw)
	if err != nil {
		return fmt.Errorf("Game.json：%w", err)
	}
	if err = validateGameSlot(doc); err != nil {
		return err
	}
	updated := doc.replace(map[string]string{gameSlotKey: strconv.Itoa(index)})
	_, err = atomicWrite(path, Hash(raw), updated, checkGame, validateGameSlot, false)
	return err
}

func validateGameSlot(doc *document) error {
	if _, err := strconv.ParseInt(string(doc.values[gameSlotKey]), 10, 32); err != nil {
		return fmt.Errorf("Game.json 缺少有效的 SaverSlotIndex 整数")
	}
	return nil
}
