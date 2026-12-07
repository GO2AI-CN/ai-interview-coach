// 长期记忆写入 demo：第二场面试结束后，Extractor 产出三态决策并落库。
// 覆盖四种典型情况：新信息覆盖旧事实、同一主题最新表现、
// 全新薄弱点新增、失效事实删除，外加一条幻觉 ID 演示防御。
// Extractor 用脚本实现，不接大模型也能复现；生产版提示词见文章。
// 运行：go run ./cmd/memory-extract-demo
package main

import (
	"context"
	"fmt"
	"log"

	"ai-interview-coach/memory"
)

// scriptedExtractor 模拟 LLM 的决策输出：针对第二场会话写死的决策清单。
// 生产环境换成「已有记忆 JSON + 会话记录 → LLM → decisions JSON」。
type scriptedExtractor struct{}

func (scriptedExtractor) Extract(_ context.Context, _ []memory.Turn, _ []memory.Entry) ([]memory.Decision, error) {
	return []memory.Decision{
		{Op: memory.OpUpdate, TargetID: "mem-2", Reason: "经验年限有新信息，覆盖旧事实",
			Entry: memory.Entry{Kind: memory.KindSemantic, Importance: 0.7, Source: "session-2",
				Content: "目标岗位 Go 后端，4 年经验，最近一年在做 K8s"}},
		{Op: memory.OpUpdate, TargetID: "mem-1", Reason: "同一主题有了最新表现，旧薄弱点已不成立",
			Entry: memory.Entry{Kind: memory.KindEpisodic, Importance: 0.4, Source: "session-2",
				Content: "goroutine 泄漏题：第二次面试追问答上来了（第二次表现覆盖第一次）"}},
		{Op: memory.OpAdd, Reason: "全新薄弱点，库中无对应记忆",
			Entry: memory.Entry{Kind: memory.KindEpisodic, Importance: 0.85, Source: "session-2",
				Content: "errgroup 与 WaitGroup 区别答错，以为 errgroup 不会取消其他 goroutine"}},
		{Op: memory.OpUpdate, TargetID: "mem-3", Reason: "偏好冲突，新偏好覆盖旧偏好",
			Entry: memory.Entry{Kind: memory.KindProcedure, Importance: 0.6, Source: "session-2",
				Content: "卡壳时直接给答案，不要先给提示（用户第二场明确要求）"}},
		{Op: memory.OpDelete, TargetID: "mem-4", Reason: "临时事实已失效"},
		{Op: memory.OpDelete, TargetID: "mem-99", Reason: "这条是模型幻觉，Apply 应跳过"},
	}, nil
}

func main() {
	ctx := context.Background()
	store := memory.NewInMemoryStore()

	// 第一场面试沉淀的记忆（即第 1 篇 demo 的产物，外加一条临时事实）
	for _, m := range []memory.Entry{
		{Kind: memory.KindEpisodic, Content: "goroutine 泄漏题：能说出 channel 未关闭，但追问具体场景时沉默", Importance: 0.9, Source: "session-1"},
		{Kind: memory.KindSemantic, Content: "目标岗位是 Go 后端，自称 3 年经验", Importance: 0.7, Source: "session-1"},
		{Kind: memory.KindProcedure, Content: "追问卡壳时先给提示，不要直接公布答案", Importance: 0.6, Source: "session-1"},
		{Kind: memory.KindSemantic, Content: "候选人下周要去面试字节", Importance: 0.5, Source: "session-1"},
	} {
		if err := store.Save(ctx, m); err != nil {
			log.Fatal(err)
		}
	}

	// 第二场面试记录（内容从略，脚本决策不依赖原文）
	turns := []memory.Turn{{Role: "candidate", Text: "（第二场面试问答记录……）"}}
	existing, err := store.Recall(ctx, memory.Query{})
	if err != nil {
		log.Fatal(err)
	}
	ds, err := (scriptedExtractor{}).Extract(ctx, turns, existing)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("===== Extractor 输出的决策 =====")
	for _, d := range ds {
		fmt.Printf("%-6s %-6s %s\n", d.Op, d.TargetID, d.Reason)
	}
	if err := memory.Apply(ctx, store, ds); err != nil {
		log.Fatal(err)
	}

	final, err := store.Recall(ctx, memory.Query{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n===== 落库后的记忆（共 %d 条）=====\n", len(final))
	for _, e := range final {
		fmt.Printf("[%s|%s] %s\n", e.ID, e.Kind, e.Content)
	}
}
