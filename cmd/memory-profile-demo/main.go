// 画像记忆 demo：第二场面试只提交增量 Patch，旧画像由 Go 确定性合并。
// ProfileExtractor 用固定脚本模拟 LLM，不接大模型也能复现。
// 运行：go run ./cmd/memory-profile-demo
package main

import (
	"context"
	"fmt"
	"log"

	"ai-interview-coach/memory"
)

type scriptedProfiler struct{}

func text(v string) *string { return &v }

func status(v memory.SkillStatus) *memory.SkillStatus { return &v }

func (scriptedProfiler) ExtractProfile(_ context.Context, _ []memory.Turn, _ memory.Profile) (memory.ProfilePatch, error) {
	return memory.ProfilePatch{
		Experience: text("4 年 Go 后端经验，最近一年在做 K8s"),
		Skills: []memory.SkillPatch{
			{Dimension: "goroutine 泄漏排查", Status: status(memory.SkillSolid),
				Evidence: text("第二场能用 pprof goroutine profile 对比定位泄漏")},
			{Dimension: "errgroup 并发控制", Status: status(memory.SkillWeak),
				Evidence: text("第二场误以为 errgroup 出错不会取消其他 goroutine")},
			{Dimension: "GC 调优", Remove: true}, // 上一场误记的薄弱项，本场确认不成立
		},
		AddPreferences:    []string{"卡壳时先给提示，保留一轮思考时间"},
		RemovePreferences: []string{"每场只问 3 题（临时设置）"},
	}, nil
}

func main() {
	before := memory.Profile{
		TargetRole: "Go 后端工程师",
		Experience: "3 年 Go 后端经验",
		Skills: []memory.Skill{
			{Dimension: "goroutine 泄漏排查", Status: memory.SkillWeak, Evidence: "第一场知道 channel 未关闭，但不会用 pprof"},
			{Dimension: "GC 调优", Status: memory.SkillWeak, Evidence: "第一场记录，后续确认是误判"},
		},
		Preferences: []string{"每场只问 3 题（临时设置）"},
	}
	turns := []memory.Turn{{Role: "candidate", Text: "（第二场面试问答记录……）"}}
	patch, err := (scriptedProfiler{}).ExtractProfile(context.Background(), turns, before)
	if err != nil {
		log.Fatal(err)
	}
	after, err := memory.MergeProfile(before, patch)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("===== 合并后的稳定画像 =====")
	fmt.Printf("目标岗位：%s\n经验：%s\n", after.TargetRole, after.Experience)
	for _, skill := range after.Skills {
		fmt.Printf("- %s [%s] %s\n", skill.Dimension, skill.Status, skill.Evidence)
	}
	for _, preference := range after.Preferences {
		fmt.Printf("- 偏好：%s\n", preference)
	}
	fmt.Println("\n===== 下一场注入面试官的上下文 =====")
	fmt.Print(memory.CoachContext(after))
}
