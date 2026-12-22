package editor

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

const (
	dbSlotKey    = "slot"
	dbAccountKey = "account"
)

// DBSave is one editable slot stored in the game's SQLite database.
type DBSave struct {
	Slot    int    `json:"slot"`
	Account string `json:"account"`
}

type dbSource struct {
	Path     string
	Slot     int
	Account  string
	Selected bool
}

// DBLocator identifies one slot row inside a database without changing the
// existing string-based save API.
func DBLocator(path string, slot int, account string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	query := url.Values{}
	query.Set(dbSlotKey, strconv.Itoa(slot))
	if account != "" {
		query.Set(dbAccountKey, account)
	}
	return path + "?" + query.Encode()
}

func parseDBPath(path string) (dbSource, bool, error) {
	base, query, hasQuery := strings.Cut(path, "?")
	if !strings.EqualFold(filepath.Ext(base), ".db") {
		return dbSource{}, false, nil
	}
	source := dbSource{Path: base, Slot: -1}
	if !hasQuery {
		return source, true, nil
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return dbSource{}, true, fmt.Errorf("存档定位参数无效：%w", err)
	}
	if text := values.Get(dbSlotKey); text != "" {
		slot, err := strconv.Atoi(text)
		if err != nil || slot < 0 {
			return dbSource{}, true, fmt.Errorf("存档槽位无效")
		}
		source.Slot, source.Selected = slot, true
	}
	source.Account = values.Get(dbAccountKey)
	return source, true, nil
}

// BackupBase keeps database backups separate for every slot and account.
func BackupBase(path string) string {
	source, ok, err := parseDBPath(path)
	if !ok || err != nil {
		return path
	}
	base := source.Path
	if source.Slot >= 0 {
		base += fmt.Sprintf(".slot%d", source.Slot)
		if source.Account != "" {
			base += "." + Hash([]byte(source.Account))[:8]
		}
	}
	return base
}

func dbURI(path string) string {
	path = strings.ReplaceAll(path, `\`, "/")
	path = strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F").Replace(path)
	return "file:" + path
}

func openDB(path string, readOnly bool) (*sql.DB, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("存档不是普通文件：%s", path)
	}
	dsn := dbURI(path)
	if readOnly {
		dsn += "?mode=ro"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// DBSaves lists the non-empty slot rows of a game.db.
func DBSaves(path string) ([]DBSave, error) {
	db, err := openDB(path, true)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT slotIndex, userAccount
		FROM slot WHERE length(jsonString) > 0 ORDER BY slotIndex, userAccount`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	saves := []DBSave{}
	for rows.Next() {
		var save DBSave
		if err = rows.Scan(&save.Slot, &save.Account); err != nil {
			return nil, err
		}
		saves = append(saves, save)
	}
	return saves, rows.Err()
}

func resolveDBSource(source dbSource) (dbSource, error) {
	if source.Selected {
		return source, nil
	}
	saves, err := DBSaves(source.Path)
	if err != nil {
		return source, err
	}
	if len(saves) == 0 {
		return source, fmt.Errorf("game.db 中没有可编辑的存档")
	}
	if len(saves) == 1 {
		source.Slot, source.Account, source.Selected = saves[0].Slot, saves[0].Account, true
		return source, nil
	}
	if account, slot, ok := dbConfigPosition(source.Path); ok {
		for _, save := range saves {
			if save.Slot == slot && save.Account == account {
				source.Slot, source.Account, source.Selected = slot, account, true
				return source, nil
			}
		}
	}
	return source, fmt.Errorf("game.db 含多个存档，请从下拉框选择具体槽位")
}

func dbConfigPosition(path string) (string, int, bool) {
	db, err := openDB(path, true)
	if err != nil {
		return "", 0, false
	}
	defer db.Close()
	var account, raw string
	if err = db.QueryRow(`SELECT userAccount, jsonString FROM config ORDER BY id LIMIT 1`).Scan(&account, &raw); err != nil {
		return "", 0, false
	}
	doc, err := parse([]byte(raw))
	if err != nil {
		return "", 0, false
	}
	slot, err := strconv.Atoi(string(doc.values[gameSlotKey]))
	if err != nil {
		return "", 0, false
	}
	return account, slot, true
}

func readDB(source dbSource) (string, []byte, error) {
	absolute, err := filepath.Abs(source.Path)
	if err != nil {
		return "", nil, err
	}
	source.Path = absolute
	if source, err = resolveDBSource(source); err != nil {
		return "", nil, err
	}
	locator := DBLocator(source.Path, source.Slot, source.Account)
	db, err := openDB(source.Path, true)
	if err != nil {
		return "", nil, err
	}
	defer db.Close()
	var text string
	err = db.QueryRow(`SELECT jsonString FROM slot WHERE slotIndex = ? AND userAccount = ?`, source.Slot, source.Account).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, fmt.Errorf("存档槽位不存在")
	}
	if err != nil {
		return "", nil, err
	}
	raw := []byte(text)
	if len(raw) > MaxSize {
		return "", nil, fmt.Errorf("存档超过 16 MB")
	}
	doc, err := parse(raw)
	if err != nil {
		return "", nil, err
	}
	if err = validate(doc); err != nil {
		return "", nil, err
	}
	return locator, raw, nil
}
