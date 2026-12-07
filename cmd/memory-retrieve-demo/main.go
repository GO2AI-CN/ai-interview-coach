// 记忆检索 demo：同一查询下，语义分、时间衰减和重要性共同决定排序。
// SemanticScorer 用固定分数模拟 embedding，不接大模型也能复现。
// 运行：go run ./cmd/memory-retrieve-demo
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"ai-interview-coach/memory"
)

// scriptedScorer 模拟真实语义检索的输出，只负责给候选记忆打分。
type scriptedScorer map[string]float64

func (s scriptedScorer) Score(_ context.Context, _ string, e memory.Entry) (float64, error) {
	return s[e.ID], nil
}

func main() {
	ctx := context.Background()
	store := memory.NewInMemoryStore()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	entries := []memory.Entry{
		{ID: "mem-leak", Kind: memory.KindEpisodic, Importance: 0.9,
			Content: "goroutine 泄漏题：知道 channel 未关闭，但不会用 pprof 定位", CreatedAt: now.AddDate(0, 0, -20)},
		{ID: "mem-basic", Kind: memory.KindEpisodic, Importance: 0.2,
			Content: "昨天复习了 go 语句启动 goroutine 的基本语法", CreatedAt: now.AddDate(0, 0, -1)},
		{ID: "mem-gc", Kind: memory.KindEpisodic, Importance: 0.7,
			Content: "GC 调优题能说出 GOGC，但不清楚 pprof heap 的使用", CreatedAt: now.AddDate(0, 0, -7)},
		{ID: "mem-job", Kind: memory.KindSemantic, Importance: 0.8,
			Content: "目标岗位是 Go 后端，期望薪资 25K", CreatedAt: now.AddDate(0, 0, -2)},
		{ID: "mem-old", Kind: memory.KindEpisodic, Importance: 0.4,
			Content: "四个月前笼统看过一次 goroutine 泄漏文章", CreatedAt: now.AddDate(0, 0, -120)},
	}
	for _, e := range entries {
		if err := store.Save(ctx, e); err != nil {
			log.Fatal(err)
		}
	}

	// 查询是“如何排查 goroutine 泄漏”，五个语义分由脚本模拟。
	scorer := scriptedScorer{
		"mem-leak": 0.96, "mem-basic": 0.82, "mem-gc": 0.55,
		"mem-job": 0.05, "mem-old": 0.66,
	}
	results, err := memory.Retrieve(ctx, store, scorer, "如何排查 goroutine 泄漏", memory.RetrieveOptions{
		Now: now, HalfLife: 30 * 24 * time.Hour,
		Weights:  memory.ScoreWeights{Semantic: 0.55, Recency: 0.25, Importance: 0.20},
		MinScore: 0.50, Limit: 3,
	})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("排名  记忆ID      语义   新鲜度  重要性  总分")
	for i, r := range results {
		fmt.Printf("%-4d %-11s %.2f   %.2f    %.2f    %.3f\n",
			i+1, r.ID, r.SemanticScore, r.RecencyScore, r.Importance, r.FinalScore)
	}
	fmt.Println("\n进入面试教练上下文的记忆：")
	for _, r := range results {
		fmt.Printf("- %s\n", r.Content)
	}
}
