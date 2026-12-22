package editor

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

func saveDB(source dbSource, expectedHash string, updated []byte, checkGame func() (bool, error)) (string, error) {
	doc, err := parse(updated)
	if err != nil {
		return "", err
	}
	if err = validate(doc); err != nil {
		return "", err
	}
	if source, err = resolveDBSource(source); err != nil {
		return "", err
	}
	locator := DBLocator(source.Path, source.Slot, source.Account)
	return updateDBJSON(source.Path,
		`SELECT id, jsonString FROM slot WHERE slotIndex = ? AND userAccount = ?`,
		[]any{source.Slot, source.Account},
		`UPDATE slot SET jsonString = ? WHERE id = ?`,
		expectedHash, updated, checkGame, BackupBase(locator), validate)
}

func syncDBSlot(source dbSource, checkGame func() (bool, error)) error {
	source, err := resolveDBSource(source)
	if err != nil {
		return err
	}
	id, raw, err := readConfigRow(source.Path, source.Account)
	if err != nil {
		return err
	}
	doc, err := parse(raw)
	if err != nil {
		return fmt.Errorf("config：%w", err)
	}
	if err = validateGameSlot(doc); err != nil {
		return err
	}
	index := strconv.Itoa(source.Slot)
	if string(doc.values[gameSlotKey]) == index {
		return nil
	}
	updated := doc.replace(map[string]string{gameSlotKey: index})
	_, err = updateDBJSON(source.Path,
		`SELECT id, jsonString FROM config WHERE id = ?`,
		[]any{id},
		`UPDATE config SET jsonString = ? WHERE id = ?`,
		Hash(raw), updated, checkGame, "", validateGameSlot)
	return err
}

func readConfigRow(path, account string) (int64, []byte, error) {
	db, err := openDB(path, true)
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	var id int64
	var text string
	err = db.QueryRow(`SELECT id, jsonString FROM config WHERE userAccount = ? ORDER BY id LIMIT 1`, account).Scan(&id, &text)
	if errors.Is(err, sql.ErrNoRows) {
		// Older databases only have one config row without an account.
		var count int
		if countErr := db.QueryRow(`SELECT count(*) FROM config`).Scan(&count); countErr == nil && count == 1 {
			err = db.QueryRow(`SELECT id, jsonString FROM config`).Scan(&id, &text)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, fmt.Errorf("game.db 缺少 config 设置")
	}
	if err != nil {
		return 0, nil, err
	}
	return id, []byte(text), nil
}

// updateDBJSON replaces one JSON text value inside an immediate transaction.
// The hash of the current value is checked again after the write lock is held.
func updateDBJSON(path, selectSQL string, selectArgs []any, updateSQL string, expectedHash string, updated []byte, checkGame func() (bool, error), backupBase string, validateUpdated func(*document) error) (string, error) {
	guard := func() error {
		running, err := checkGame()
		if err != nil {
			return err
		}
		if running {
			return fmt.Errorf("游戏仍在运行，请正常退出游戏后再保存")
		}
		return nil
	}
	if err := guard(); err != nil {
		return "", err
	}
	db, err := openDB(path, false)
	if err != nil {
		return "", err
	}
	defer db.Close()
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return "", fmt.Errorf("无法锁定存档数据库，请退出游戏或云同步后重试：%w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()
	var id int64
	var current string
	if err = conn.QueryRowContext(ctx, selectSQL, selectArgs...).Scan(&id, &current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("存档记录不存在")
		}
		return "", err
	}
	if Hash([]byte(current)) != expectedHash {
		return "", fmt.Errorf("存档已被修改，请重新加载")
	}
	if bytes.Equal([]byte(current), updated) {
		return "", nil
	}
	doc, err := parse(updated)
	if err != nil {
		return "", err
	}
	if err = validateUpdated(doc); err != nil {
		return "", err
	}
	var backup string
	if backupBase != "" {
		if backup, err = writeBackup(backupBase, []byte(current)); err != nil {
			return "", err
		}
	}
	if err = guard(); err != nil {
		return "", err
	}
	result, err := conn.ExecContext(ctx, updateSQL, string(updated), id)
	if err != nil {
		return "", err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected != 1 {
		return "", fmt.Errorf("存档记录更新失败")
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return "", fmt.Errorf("提交存档失败：%w", err)
	}
	committed = true
	var verify string
	if err = conn.QueryRowContext(ctx, selectSQL, selectArgs...).Scan(&id, &verify); err != nil || verify != string(updated) {
		if backup != "" {
			return "", fmt.Errorf("写入校验失败，备份位于 %s", backup)
		}
		return "", fmt.Errorf("写入校验失败")
	}
	return backup, nil
}
