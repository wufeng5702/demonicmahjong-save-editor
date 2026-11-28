package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const oldRoles = `[
      {"CharacterID":1, "level":4, "highestDifficulty":5, "future":79228162514264337593543950335.0},
      {"CharacterID":999, "highestDifficulty":4}
    ]`

const oldTalents = `[
    {"type":110, "Level":1, "tokenCost":500, "needShowUnlock":true, "future":79228162514264337593543950335.0},
    {"type":999, "Level":12, "tokenCost":0, "needShowUnlock":true},
    {"type":311, "Level":2, "tokenCost":2500, "needShowUnlock":false}
  ]`

func progressionFixture() []byte {
	return bytes.Replace(fixture(), []byte(`"AccountGameData":{"achievements":{`), []byte(`"DlcEnabledStates":{"dlc_1":true,"dlc_2":false},
  "DifficultySaveList":[{"id":1,"completed":{"6":4,"9":2}}],
  "TalentList" : `+oldTalents+`,
  "AccountGameData":{
    "currency" : {"lowTokenCount":12, "premiumTokenCount":34},
    "achievements":{
      "ownedRoleSet" : `+oldRoles+`,
      "_difficultyInfo" : {"highestDifficulty" : 7,"highestDifficulty_Character":1},
      `), 1)
}

func TestProgressionCombinedPreviewSaveAndRetry(t *testing.T) {
	raw := progressionFixture()
	path := filepath.Join(t.TempDir(), "Slot0.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	save, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	progress := save.Progression
	if progress.Difficulty == nil || *progress.Difficulty != (DifficultySetting{Current: 7, Min: 6, Max: 9}) ||
		progress.LockedRoles == nil || *progress.LockedRoles != 33 || progress.UnmaxedTalents == nil || *progress.UnmaxedTalents != 23 {
		t.Fatalf("unexpected progression: %+v", progress)
	}

	request := req(raw)
	request.Fields = map[string]string{currencyPrefix + "lowTokenCount": "15"}
	difficulty := 6
	request.Progression = ProgressionEdit{Difficulty: &difficulty, UnlockRoles: true, MaxTalents: true}
	updated, preview, err := Build(raw, request, catalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, change := range preview.Changes {
		labels = append(labels, change.Label)
	}
	if !slices.Equal(labels, []string{"修为", "账号最高难度", "已解锁角色", "满级天赋"}) || preview.PreviewHash != Hash(updated) {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	output, _ := parse(updated)
	account, _ := accountCurrency(output)
	achievements, _ := parse(account.values[achievementsKey])
	roles := string(achievements.values[ownedRolesKey])
	if !strings.HasPrefix(roles, strings.TrimSuffix(oldRoles, "\n    ]")+",") || !strings.HasSuffix(roles, "\n    ]") {
		t.Fatalf("original role records or spacing changed: %s", roles)
	}
	if !strings.Contains(roles, `{"CharacterID":2,"level":1,"activeSkillLevel":1,"passiveSkillLevel":1,"relicPoolEnable":false,"exclusiveRelicPoolEnable":false,"highestDifficulty":0,"skinID":0}`) {
		t.Fatal("new role did not use initial values")
	}
	roleRecords, err := decode[[]struct{ CharacterID int }](achievements.values[ownedRolesKey])
	if err != nil || len(roleRecords) != 35 {
		t.Fatalf("unexpected role list: %s (%v)", roles, err)
	}
	ids := map[int]bool{}
	for _, role := range roleRecords {
		if ids[role.CharacterID] {
			t.Fatalf("duplicate role: %d", role.CharacterID)
		}
		ids[role.CharacterID] = true
	}
	for _, id := range []int{18, 19, 28, 32, 46, 47, 48, 49, 50, 51, 101} {
		if ids[id] {
			t.Errorf("included unavailable or non-playable role %d", id)
		}
	}
	if !ids[45] || !ids[999] {
		t.Fatal("enabled DLC role or existing unknown role is missing")
	}
	talents := string(output.values[talentListKey])
	upgradedOldTalents := strings.Replace(oldTalents, `"Level":1, "tokenCost":500, "needShowUnlock":true`, `"Level":3, "tokenCost":500, "needShowUnlock":false`, 1)
	if !strings.HasPrefix(talents, strings.TrimSuffix(upgradedOldTalents, "\n  ]")+",") || !strings.HasSuffix(talents, "\n  ]") {
		t.Fatalf("unmodified talent data or spacing changed: %s", talents)
	}
	allTalents, err := decode[[]struct {
		Type           int  `json:"type"`
		Level          int  `json:"Level"`
		TokenCost      int  `json:"tokenCost"`
		NeedShowUnlock bool `json:"needShowUnlock"`
	}](output.values[talentListKey])
	if err != nil || len(allTalents) != 25 {
		t.Fatalf("unexpected talent list: %s (%v)", talents, err)
	}
	for _, talent := range allTalents[3:] {
		if talent.Level != talentMaxLevels[talent.Type] || talent.TokenCost != 0 || talent.NeedShowUnlock {
			t.Errorf("unexpected new talent: %+v", talent)
		}
	}
	restored := bytes.Replace(updated, []byte(roles), []byte(oldRoles), 1)
	restored = bytes.Replace(restored, []byte(talents), []byte(oldTalents), 1)
	restored = bytes.Replace(restored, []byte(`"highestDifficulty" : 6`), []byte(`"highestDifficulty" : 7`), 1)
	restored = bytes.Replace(restored, []byte(`"lowTokenCount":15`), []byte(`"lowTokenCount":12`), 1)
	if !bytes.Equal(restored, raw) {
		t.Fatal("bytes outside the four requested changes were modified")
	}

	backup, err := AtomicSave(path, save.Hash, updated, func() (bool, error) { return false, nil })
	if err != nil {
		t.Fatal(err)
	}
	backedUp, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(backedUp, raw) {
		t.Fatalf("backup did not preserve the original: %v", err)
	}
	saved, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Hash != preview.PreviewHash || saved.Progression.Difficulty.Current != 6 || *saved.Progression.LockedRoles != 0 || *saved.Progression.UnmaxedTalents != 0 {
		t.Fatalf("unexpected saved state: %+v", saved.Progression)
	}
	request.Hash = saved.Hash
	again, retry, err := Build(updated, request, catalogFixture())
	if err != nil || !bytes.Equal(again, updated) || len(retry.Changes) != 0 {
		t.Fatalf("repeat operation changed the save: %+v (%v)", retry, err)
	}
}

func TestDifficultyRejectsValuesOutsideRangeAndBelowClears(t *testing.T) {
	raw := progressionFixture()
	for _, edit := range []struct {
		input int
		want  string
	}{{0, "1 至 9"}, {10, "1 至 9"}, {5, "难度 6"}} {
		request := req(raw)
		request.Progression.Difficulty = &edit.input
		if _, _, err := Build(raw, request, catalogFixture()); err == nil || !strings.Contains(err.Error(), edit.want) {
			t.Errorf("difficulty %d: got %v, want %s", edit.input, err, edit.want)
		}
	}
	withoutClear := bytes.Replace(raw, []byte(`"6":4`), []byte(`"6":3`), 1)
	request := req(withoutClear)
	difficulty := 4
	request.Progression.Difficulty = &difficulty
	if _, _, err := Build(withoutClear, request, catalogFixture()); err == nil || !strings.Contains(err.Error(), "难度 5") {
		t.Fatalf("per-role clear did not enforce the floor: %v", err)
	}
	difficulty = 9
	request.Hash = Hash(raw)
	if _, _, err := Build(raw, request, catalogFixture()); err != nil {
		t.Fatalf("valid upper bound was rejected: %v", err)
	}
}

func TestProgressionUnavailableOnOldSaveAndStartsFromEmptyLists(t *testing.T) {
	old := fixture()
	one := 1
	for _, edit := range []ProgressionEdit{{Difficulty: &one}, {UnlockRoles: true}, {MaxTalents: true}} {
		request := req(old)
		request.Progression = edit
		if _, _, err := Build(old, request, catalogFixture()); err == nil {
			t.Errorf("accepted action on missing progression field: %+v", edit)
		}
	}
	if updated, preview, err := Build(old, req(old), catalogFixture()); err != nil || !bytes.Equal(old, updated) || len(preview.Changes) != 0 {
		t.Fatalf("older save no-op failed: %v", err)
	}
	raw := bytes.Replace(progressionFixture(), []byte(oldRoles), []byte("[ \n ]"), 1)
	raw = bytes.Replace(raw, []byte(oldTalents), []byte(`null`), 1)
	raw = bytes.Replace(raw, []byte(`"dlc_2":false`), []byte(`"dlc_2":true`), 1)
	raw = bytes.Replace(raw, []byte(`{"6":4,"9":2}`), []byte(`{}`), 1)
	raw = bytes.Replace(raw, []byte(`"highestDifficulty" : 7`), []byte(`"highestDifficulty" : -1`), 1)
	request := req(raw)
	request.Progression = ProgressionEdit{Difficulty: &one, UnlockRoles: true, MaxTalents: true}
	updated, _, err := Build(raw, request, catalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{`"CharacterID":46,`, `"CharacterID":50,`, `"CharacterID":51,`, `"type":401,"Level":31,`, `"type":500,"Level":1,`, `"highestDifficulty" : 1`} {
		if !bytes.Contains(updated, []byte(id)) {
			t.Errorf("missing %s after applying edits to empty lists", id)
		}
	}
}
