package editor

import (
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

const (
	achievementsKey      = "achievements"
	difficultyInfoKey    = "_difficultyInfo"
	highestDifficultyKey = "highestDifficulty"
	ownedRolesKey        = "ownedRoleSet"
	talentListKey        = "TalentList"
	maxDifficulty        = 9
	clearedFinalStage    = 4
)

// PlayerCharacterOrderConfig and CharactorLockList, with DLC membership from DlcConfigList.
// 小红帽's job forms (47–49) do not have their own account records.
var baseRoleIDs = [...]int{2, 1, 10, 25, 26, 4, 11, 12, 27, 5, 8, 7, 24, 29, 31, 9, 20, 17, 21, 22, 39, 23, 37, 38, 33, 34, 35, 36}

// Steam full-edition TalentPayloadList: the level cap is len(paramArray)-1.
var talentMaxLevels = map[int]int{
	10: 2, 100: 1, 110: 3, 121: 1, 122: 4, 130: 4, 150: 4, 160: 2,
	200: 4, 210: 4, 211: 4, 212: 2, 220: 3, 230: 4, 240: 2, 250: 4,
	300: 2, 311: 2, 320: 2, 400: 27, 401: 31, 402: 26, 403: 8, 500: 1,
}

type DifficultySetting struct {
	Current int `json:"current"`
	Min     int `json:"min"`
	Max     int `json:"max"`
}

type ProgressionSnapshot struct {
	Difficulty     *DifficultySetting `json:"difficulty,omitempty"`
	LockedRoles    *int               `json:"lockedRoles,omitempty"`
	UnmaxedTalents *int               `json:"unmaxedTalents,omitempty"`
}

type ProgressionEdit struct {
	Difficulty  *int `json:"difficulty,omitempty"`
	UnlockRoles bool `json:"unlockRoles,omitempty"`
	MaxTalents  bool `json:"maxTalents,omitempty"`
}

type progressionState struct {
	achievements   *document
	difficultyInfo *document
	summary        ProgressionSnapshot
	roles          *arrayDocument
	lockedRoleIDs  []int
	talents        *arrayDocument
	talentChanges  map[int]string
	newTalents     []string
}

func readProgression(save, account *document) progressionState {
	state := progressionState{}
	if account != nil {
		state.achievements, _ = parse(account.values[achievementsKey])
	}
	if state.achievements != nil {
		roles, locked, highest := readRoleProgress(save, state.achievements.values[ownedRolesKey])
		if roles != nil {
			state.roles, state.lockedRoleIDs = roles, locked
			remaining := len(locked)
			state.summary.LockedRoles = &remaining
			state.difficultyInfo, state.summary.Difficulty = readDifficulty(state.achievements.values[difficultyInfoKey], save.values["DifficultySaveList"], highest)
		}
	}
	state.talents, state.talentChanges, state.newTalents = readTalentProgress(save.values[talentListKey])
	if state.talents != nil {
		remaining := len(state.talentChanges) + len(state.newTalents)
		state.summary.UnmaxedTalents = &remaining
	}
	return state
}

func readDifficulty(raw, history jsontext.Value, roleHigh int) (*document, *DifficultySetting) {
	info, err := parse(raw)
	if err != nil {
		return nil, nil
	}
	current, err := strconv.Atoi(string(info.values[highestDifficultyKey]))
	recordHigh, ok := completedDifficulty(history)
	if err != nil || !ok {
		return nil, nil
	}
	return info, &DifficultySetting{Current: current, Min: max(1, roleHigh, recordHigh), Max: maxDifficulty}
}

func readRoleProgress(save *document, raw jsontext.Value) (*arrayDocument, []int, int) {
	list, err := parseArray(raw)
	if err != nil {
		return nil, nil, 0
	}
	owned := make(map[int]bool, len(list.rows))
	highest := 0
	for _, row := range list.rows {
		role, err := decode[struct {
			ID         int `json:"CharacterID"`
			Difficulty int `json:"highestDifficulty"`
		}](list.raw[row.start:row.end])
		if err != nil || role.ID <= 0 {
			return nil, nil, 0
		}
		owned[role.ID] = true
		highest = max(highest, role.Difficulty)
	}
	eligible := slices.Clone(baseRoleIDs[:])
	if enabled, err := decode[map[string]bool](save.values["DlcEnabledStates"]); err == nil {
		if enabled["dlc_1"] {
			eligible = append(eligible, 41, 40, 42, 43, 44, 45)
		}
		if enabled["dlc_2"] {
			eligible = append(eligible, 46, 50, 51)
		}
	}
	return list, slices.DeleteFunc(eligible, func(id int) bool { return owned[id] }), highest
}

func completedDifficulty(raw jsontext.Value) (int, bool) {
	if len(raw) == 0 {
		return 0, true // Older saves may only have the per-role record.
	}
	rows, err := decode[[]struct {
		Completed map[int]int `json:"completed"`
	}](raw)
	if err != nil {
		return 0, false
	}
	highest := 0
	for _, row := range rows {
		for difficulty, stage := range row.Completed {
			if stage == clearedFinalStage {
				highest = max(highest, difficulty)
			}
		}
	}
	return highest, true
}

func readTalentProgress(raw jsontext.Value) (*arrayDocument, map[int]string, []string) {
	list, err := parseArray(raw)
	if err != nil {
		return nil, nil, nil
	}
	changes := map[int]string{}
	seen := map[int]bool{}
	for index, row := range list.rows {
		doc, err := parse(list.raw[row.start:row.end])
		if err != nil {
			return nil, nil, nil
		}
		id, err := strconv.Atoi(string(doc.values["type"]))
		if err != nil {
			return nil, nil, nil
		}
		limit, known := talentMaxLevels[id]
		if !known {
			continue
		}
		level, err := strconv.Atoi(string(doc.values["Level"]))
		if err != nil || seen[id] {
			return nil, nil, nil
		}
		seen[id] = true
		if level < limit {
			updates := map[string]string{"Level": strconv.Itoa(limit)}
			if string(doc.values["needShowUnlock"]) == "true" {
				updates["needShowUnlock"] = "false"
			}
			changes[index] = string(doc.replace(updates))
		}
	}
	var additions []string
	for _, id := range slices.Sorted(maps.Keys(talentMaxLevels)) {
		if !seen[id] {
			additions = append(additions, fmt.Sprintf(`{"type":%d,"Level":%d,"tokenCost":0,"needShowUnlock":false}`, id, talentMaxLevels[id]))
		}
	}
	return list, changes, additions
}

func (p progressionState) apply(edit ProgressionEdit, accountChanges, saveChanges map[string]string) ([]Change, error) {
	var preview []Change
	achievementChanges := map[string]string{}
	if value := edit.Difficulty; value != nil {
		difficulty := p.summary.Difficulty
		if difficulty == nil {
			return nil, fmt.Errorf("当前存档无有效的账号或角色难度记录")
		}
		if *value < 1 || *value > difficulty.Max {
			return nil, fmt.Errorf("账号最高难度必须在 1 至 %d 之间", difficulty.Max)
		}
		if *value < difficulty.Min {
			return nil, fmt.Errorf("账号最高难度不能低于角色已通关的难度 %d", difficulty.Min)
		}
		if *value != difficulty.Current {
			before, after := strconv.Itoa(difficulty.Current), strconv.Itoa(*value)
			achievementChanges[difficultyInfoKey] = string(p.difficultyInfo.replace(map[string]string{highestDifficultyKey: after}))
			preview = append(preview, Change{accountDataKey + "." + achievementsKey + "." + difficultyInfoKey + "." + highestDifficultyKey, "账号最高难度", before, after})
		}
	}
	if edit.UnlockRoles {
		if p.roles == nil {
			return nil, fmt.Errorf("当前存档无有效的角色解锁列表")
		}
		if len(p.lockedRoleIDs) != 0 {
			additions := make([]string, 0, len(p.lockedRoleIDs))
			for _, id := range p.lockedRoleIDs {
				additions = append(additions, fmt.Sprintf(`{"CharacterID":%d,"level":1,"activeSkillLevel":1,"passiveSkillLevel":1,"relicPoolEnable":false,"exclusiveRelicPoolEnable":false,"highestDifficulty":0,"skinID":0}`, id))
			}
			achievementChanges[ownedRolesKey] = p.roles.replace(nil, additions)
			before := len(p.roles.rows)
			preview = append(preview, Change{accountDataKey + "." + achievementsKey + "." + ownedRolesKey, "已解锁角色",
				fmt.Sprintf("%d 名", before), fmt.Sprintf("%d 名；新增 %d 名（等级和技能均为 1）", before+len(additions), len(additions))})
		}
	}
	if len(achievementChanges) != 0 {
		accountChanges[achievementsKey] = string(p.achievements.replace(achievementChanges))
	}
	if edit.MaxTalents {
		if p.talents == nil {
			return nil, fmt.Errorf("当前存档无有效的天赋列表")
		}
		if remaining := *p.summary.UnmaxedTalents; remaining != 0 {
			saveChanges[talentListKey] = p.talents.replace(p.talentChanges, p.newTalents)
			total := len(talentMaxLevels)
			preview = append(preview, Change{talentListKey, "满级天赋",
				fmt.Sprintf("%d / %d 项", total-remaining, total), fmt.Sprintf("%d / %d 项；补齐或升级 %d 项", total, total, remaining)})
		}
	}
	return preview, nil
}
