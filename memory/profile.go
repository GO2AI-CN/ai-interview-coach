package memory

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// SkillStatus 表示一个能力维度当前的掌握状态。
type SkillStatus string

const (
	SkillWeak      SkillStatus = "weak"      // 仍需针对性追问
	SkillImproving SkillStatus = "improving" // 已有进步，但证据还不足
	SkillSolid     SkillStatus = "solid"     // 已有充分证据，不再默认追问
)

// Skill 是画像中的一个能力维度；Evidence 记录判断依据而不是模型感想。
type Skill struct {
	Dimension string      `json:"dimension"`
	Status    SkillStatus `json:"status"`
	Evidence  string      `json:"evidence"`
}

// Profile 是可长期保存的稳定画像，不存放逐字聊天记录。
type Profile struct {
	TargetRole  string   `json:"target_role"`
	Experience  string   `json:"experience"`
	Skills      []Skill  `json:"skills"`
	Preferences []string `json:"preferences"`
}

// SkillPatch 用指针区分「字段未提及」和「明确写入零值」。
type SkillPatch struct {
	Dimension string       `json:"dimension"`
	Status    *SkillStatus `json:"status,omitempty"`
	Evidence  *string      `json:"evidence,omitempty"`
	Remove    bool         `json:"remove,omitempty"`
}

// ProfilePatch 只描述本场会话产生的变化，不允许模型重写整份画像。
type ProfilePatch struct {
	TargetRole        *string      `json:"target_role,omitempty"`
	Experience        *string      `json:"experience,omitempty"`
	Skills            []SkillPatch `json:"skills,omitempty"`
	AddPreferences    []string     `json:"add_preferences,omitempty"`
	RemovePreferences []string     `json:"remove_preferences,omitempty"`
}

// ProfileExtractor 从会话中产出增量；生产环境由 LLM 实现，demo 使用固定脚本。
type ProfileExtractor interface {
	ExtractProfile(ctx context.Context, turns []Turn, current Profile) (ProfilePatch, error)
}

// MergeProfile 在副本上应用 Patch，不修改调用方传入的旧画像。
func MergeProfile(old Profile, patch ProfilePatch) (Profile, error) {
	next := cloneProfile(old)
	if patch.TargetRole != nil {
		next.TargetRole = strings.TrimSpace(*patch.TargetRole)
	}
	if patch.Experience != nil {
		next.Experience = strings.TrimSpace(*patch.Experience)
	}

	index := make(map[string]int, len(next.Skills))
	for i, skill := range next.Skills {
		index[skill.Dimension] = i
	}
	for _, change := range patch.Skills {
		dimension := strings.TrimSpace(change.Dimension)
		if dimension == "" {
			return Profile{}, errors.New("能力维度不能为空")
		}
		i, exists := index[dimension]
		if change.Remove {
			if exists { // 删除不存在的维度视为无操作，避免幻觉 ID 中断整批
				next.Skills = append(next.Skills[:i], next.Skills[i+1:]...)
				rebuildSkillIndex(next.Skills, index)
			}
			continue
		}
		if !exists {
			if change.Status == nil {
				return Profile{}, fmt.Errorf("新增能力 %q 缺少状态", dimension)
			}
			next.Skills = append(next.Skills, Skill{Dimension: dimension})
			i = len(next.Skills) - 1
			index[dimension] = i
		}
		if change.Status != nil {
			if !validSkillStatus(*change.Status) {
				return Profile{}, fmt.Errorf("能力 %q 的状态无效: %q", dimension, *change.Status)
			}
			next.Skills[i].Status = *change.Status
		}
		if change.Evidence != nil {
			next.Skills[i].Evidence = strings.TrimSpace(*change.Evidence)
		}
	}
	sort.Slice(next.Skills, func(i, j int) bool {
		return next.Skills[i].Dimension < next.Skills[j].Dimension
	})
	next.Preferences = mergeStrings(next.Preferences, patch.RemovePreferences, patch.AddPreferences)
	return next, nil
}

// CoachContext 只把当前仍值得追问的能力注入面试官，不让已掌握项反复出现。
func CoachContext(p Profile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "目标岗位：%s\n经验：%s\n", p.TargetRole, p.Experience)
	for _, skill := range p.Skills {
		if skill.Status == SkillSolid {
			continue
		}
		fmt.Fprintf(&b, "待提升：%s（%s）；依据：%s\n", skill.Dimension, skill.Status, skill.Evidence)
	}
	for _, preference := range p.Preferences {
		fmt.Fprintf(&b, "面试偏好：%s\n", preference)
	}
	return b.String()
}

func validSkillStatus(s SkillStatus) bool {
	return s == SkillWeak || s == SkillImproving || s == SkillSolid
}

func rebuildSkillIndex(skills []Skill, index map[string]int) {
	for k := range index {
		delete(index, k)
	}
	for i, skill := range skills {
		index[skill.Dimension] = i
	}
}

func cloneProfile(p Profile) Profile {
	p.Skills = append([]Skill(nil), p.Skills...)
	p.Preferences = append([]string(nil), p.Preferences...)
	return p
}

// mergeStrings 先删除失效项，再去重追加；空字符串不会进入画像。
func mergeStrings(old, remove, add []string) []string {
	removed := make(map[string]bool, len(remove))
	for _, item := range remove {
		removed[strings.TrimSpace(item)] = true
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(old)+len(add))
	for _, item := range append(append([]string(nil), old...), add...) {
		item = strings.TrimSpace(item)
		if item == "" || removed[item] || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}
