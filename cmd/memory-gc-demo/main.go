package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"ai-interview-coach/memory"
)

// demoSimilarity 用规则模拟语义相似度，保证 demo 无需 API Key 也能运行。
type demoSimilarity struct{}

func (demoSimilarity) Similarity(_ context.Context, a, b memory.Entry) (float64, error) {
	if strings.Contains(a.Content, "pprof") && strings.Contains(b.Content, "pprof") {
		return 0.96, nil
	}
	return 0.20, nil
}

// demoMerger 模拟 LLM 压缩正文；ID、时间和重要性不经过模型。
type demoMerger struct{}

func (demoMerger) Merge(_ context.Context, _, _ memory.Entry) (string, error) {
	return "连续两场面试都暴露了 pprof goroutine profile 使用不熟练的问题，需要继续针对性练习。", nil
}

func main() {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
	store := memory.NewInMemoryStore()
	entries := []memory.Entry{
		{Kind: memory.KindShort, Content: "用户上一场临时要求只问三题。", Importance: 0.2, Source: "session-1", CreatedAt: now.Add(-48 * time.Hour)},
		{Kind: memory.KindEpisodic, Content: "第一场面试中，用户不会用 pprof 定位 goroutine 泄漏。", Importance: 0.7, Source: "interview-1", CreatedAt: now.Add(-20 * 24 * time.Hour)},
		{Kind: memory.KindEpisodic, Content: "第二场面试中，用户使用 pprof 的 goroutine profile 仍需要提示。", Importance: 0.9, Source: "interview-2", CreatedAt: now.Add(-2 * 24 * time.Hour)},
		{Kind: memory.KindEpisodic, Content: "用户上一场独立完成了 errgroup 并发控制题。", Importance: 0.7, Source: "interview-2", CreatedAt: now.Add(-2 * 24 * time.Hour)},
		{Kind: memory.KindSemantic, Content: "用户当前目标岗位是 Go 后端工程师。", Importance: 0.9, Source: "profile", CreatedAt: now.Add(-180 * 24 * time.Hour)},
		{Kind: memory.KindProcedure, Content: "用户卡壳时先给提示，再保留一轮思考时间。", Importance: 0.8, Source: "preference", CreatedAt: now.Add(-180 * 24 * time.Hour)},
	}
	for _, e := range entries {
		if err := store.Save(ctx, e); err != nil {
			log.Fatal(err)
		}
	}
	opt := memory.GCOptions{
		Now:       now,
		TTL:       map[memory.Kind]time.Duration{memory.KindShort: 24 * time.Hour},
		Threshold: 0.92,
	}

	fmt.Println("===== Dry-run：只生成回收报告 =====")
	plan, err := memory.RunGC(ctx, store, demoSimilarity{}, demoMerger{}, opt)
	if err != nil {
		log.Fatal(err)
	}
	printReport(plan)
	fmt.Println("过期 ID:", plan.ExpiredIDs, "待合并移除 ID:", plan.MergedIDs)

	fmt.Println("\n===== Commit：正式执行同一计划 =====")
	opt.Commit = true
	report, err := memory.RunGC(ctx, store, demoSimilarity{}, demoMerger{}, opt)
	if err != nil {
		log.Fatal(err)
	}
	printReport(report)

	fmt.Println("\n===== 回收后的记忆 =====")
	remaining, err := store.Recall(ctx, memory.Query{})
	if err != nil {
		log.Fatal(err)
	}
	for _, e := range remaining {
		fmt.Printf("%s [%s] 重要性 %.1f | %s | 来源 %s\n",
			e.ID, e.Kind, e.Importance, e.Content, e.Source)
	}
}

func printReport(r memory.GCReport) {
	fmt.Printf("条目：%d → %d；估算正文 token：%d → %d；压缩率 %.1f%%\n",
		r.BeforeEntries, r.AfterEntries, r.BeforeTokens, r.AfterTokens, r.Reduction()*100)
	fmt.Printf("过期删除 %d 条；相似合并 %d 条\n", r.Expired, r.Merged)
}
