package editor

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testGameDB(t *testing.T, slots map[int]string, accounts map[int]string, config string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "game.db")
	db, err := sql.Open("sqlite", "file:"+strings.ReplaceAll(path, `\`, "/"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`CREATE TABLE slot (id INTEGER PRIMARY KEY NOT NULL, slotIndex INTEGER NOT NULL, userAccount TEXT NOT NULL DEFAULT '', jsonString TEXT NOT NULL DEFAULT '', UNIQUE(slotIndex, userAccount))`,
		`CREATE TABLE config (id INTEGER PRIMARY KEY NOT NULL, userAccount TEXT NOT NULL DEFAULT '', jsonString TEXT NOT NULL DEFAULT '', updatedAt INTEGER NOT NULL DEFAULT (unixepoch()), UNIQUE(userAccount))`,
		`CREATE TABLE backup (id INTEGER PRIMARY KEY NOT NULL, userAccount TEXT NOT NULL DEFAULT '', slot0 TEXT NOT NULL DEFAULT '', slot1 TEXT NOT NULL DEFAULT '', slot2 TEXT NOT NULL DEFAULT '', config TEXT NOT NULL DEFAULT '', insertedAt INTEGER NOT NULL DEFAULT (unixepoch()))`,
		`CREATE TABLE version (id INTEGER PRIMARY KEY NOT NULL)`,
		`INSERT INTO version (id) VALUES (1)`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for slot, raw := range slots {
		account := accounts[slot]
		if _, err = db.Exec(`INSERT INTO slot (slotIndex, userAccount, jsonString) VALUES (?, ?, ?)`, slot, account, raw); err != nil {
			t.Fatal(err)
		}
	}
	if config != "" {
		if _, err = db.Exec(`INSERT INTO config (userAccount, jsonString) VALUES ('', ?)`, config); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func dbRow(t *testing.T, path string, slot int, account string) string {
	t.Helper()
	db, err := openDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw string
	if err = db.QueryRow(`SELECT jsonString FROM slot WHERE slotIndex = ? AND userAccount = ?`, slot, account).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDBReadsSlotThroughLocator(t *testing.T) {
	raw := string(fixture())
	path := testGameDB(t, map[int]string{0: raw}, nil, "")
	saves, err := DBSaves(path)
	if err != nil || len(saves) != 1 || saves[0].Slot != 0 || saves[0].Account != "" {
		t.Fatalf("unexpected rows: %+v (%v)", saves, err)
	}
	locator := DBLocator(path, 0, "")
	gotPath, got, err := Read(locator)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != locator || !bytes.Equal(got, fixture()) {
		t.Fatalf("locator or JSON changed: %q", gotPath)
	}
	save, err := Load(locator)
	if err != nil || save.Fields["Hp"] != "3" || save.Path != locator {
		t.Fatalf("load failed: %+v (%v)", save, err)
	}
}

func TestDBWriteOnlyChangesSelectedSlotAndKeepsBackup(t *testing.T) {
	first, second := string(fixture()), strings.Replace(string(fixture()), `"Coin":801172.2`, `"Coin":1.5`, 1)
	path := testGameDB(t, map[int]string{0: first, 1: second}, nil, "")
	locator := DBLocator(path, 0, "")
	_, raw, err := Read(locator)
	if err != nil {
		t.Fatal(err)
	}
	request := req(raw)
	request.Fields = map[string]string{"Coin": "42.5"}
	updated, _, err := Build(raw, request, catalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	closed := func() (bool, error) { return false, nil }
	backup, err := AtomicSave(locator, Hash(raw), updated, closed)
	if err != nil {
		t.Fatal(err)
	}
	if dbRow(t, path, 0, "") != string(updated) || dbRow(t, path, 1, "") != second {
		t.Fatal("wrong slot changed")
	}
	saved, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(saved, raw) {
		t.Fatalf("backup does not contain the original JSON: %v", err)
	}
	if _, err = AtomicSave(locator, Hash(raw), updated, closed); err == nil {
		t.Fatal("stale hash was accepted")
	}
}

func TestDBConfigSyncPreservesOtherBytes(t *testing.T) {
	path := testGameDB(t, map[int]string{1: string(fixture())}, nil, `{"UserGuid":"X","SaverSlotIndex":0,"Future":79228162514264337593543950335.0}`)
	locator := DBLocator(path, 1, "")
	if index, ok := GameSlotIndex(locator); !ok || index != 1 {
		t.Fatalf("slot index: %d %v", index, ok)
	}
	if err := SyncGameSlot(locator, func() (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var config string
	if err = db.QueryRow(`SELECT jsonString FROM config`).Scan(&config); err != nil {
		t.Fatal(err)
	}
	want := `{"UserGuid":"X","SaverSlotIndex":1,"Future":79228162514264337593543950335.0}`
	if config != want {
		t.Fatalf("config changed unexpectedly: %s", config)
	}
}

func TestDBMultipleSlotsNeedSelectionUnlessConfigMatches(t *testing.T) {
	path := testGameDB(t, map[int]string{0: string(fixture()), 2: string(fixture())}, nil, `{"SaverSlotIndex":2}`)
	if _, _, err := Read(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(DBLocator(path, 0, "")); err != nil {
		t.Fatal(err)
	}
}

func TestBackupBaseSeparatesDatabaseSlots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.db")
	if BackupBase(DBLocator(path, 0, "")) == BackupBase(DBLocator(path, 1, "")) {
		t.Fatal("slots share a backup prefix")
	}
	if BackupBase(DBLocator(path, 0, "A")) == BackupBase(DBLocator(path, 0, "B")) {
		t.Fatal("accounts share a backup prefix")
	}
}
