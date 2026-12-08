package memory

import (
	"reflect"
	"strings"
	"testing"
)

func TestMergeProfileAppliesIncrementalPatch(t *testing.T) {
	weak, solid := SkillWeak, SkillSolid
	old := Profile{
		TargetRole:  "Go 后端工程师",
		Experience:  "3 年经验",
		Skills:      []Skill{{Dimension: "并发", Status: weak, Evidence: "旧证据"}},
		Preferences: []string{"临时偏好"},
	}
	newEvidence := "能独立定位泄漏"
	next, err := MergeProfile(old, ProfilePatch{
		Skills: []SkillPatch{
			{Dimension: "并发", Status: &solid, Evidence: &newEvidence},
			{Dimension: "已误记项", Remove: true},
		},
		AddPreferences:    []string{"先给提示", "先给提示"},
		RemovePreferences: []string{"临时偏好"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if old.Skills[0].Status != weak || len(old.Preferences) != 1 {
		t.Fatal("MergeProfile 修改了旧画像")
	}
	if next.TargetRole != old.TargetRole || next.Skills[0].Status != solid {
		t.Fatalf("增量合并结果错误: %+v", next)
	}
	if !reflect.DeepEqual(next.Preferences, []string{"先给提示"}) {
		t.Fatalf("偏好合并结果错误: %#v", next.Preferences)
	}
	if got := CoachContext(next); strings.Contains(got, "待提升") {
		t.Fatalf("已掌握能力不应进入追问上下文: %s", got)
	}
}

func TestMergeProfileRejectsInvalidNewSkill(t *testing.T) {
	_, err := MergeProfile(Profile{}, ProfilePatch{Skills: []SkillPatch{{Dimension: "并发"}}})
	if err == nil {
		t.Fatal("新增能力缺少状态时应返回错误")
	}
}
