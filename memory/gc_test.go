package memory

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type similarityFunc func(context.Context, Entry, Entry) (float64, error)

func (f similarityFunc) Similarity(ctx context.Context, a, b Entry) (float64, error) {
	return f(ctx, a, b)
}

type mergeFunc func(context.Context, Entry, Entry) (string, error)

func (f mergeFunc) Merge(ctx context.Context, a, b Entry) (string, error) {
	return f(ctx, a, b)
}

func TestRunGCCommitExpiresAndMerges(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	store := NewInMemoryStore()
	entries := []Entry{
		{ID: "expired", Kind: KindShort, Content: "临时上下文", CreatedAt: now.Add(-24 * time.Hour)},
		{ID: "old", Kind: KindEpisodic, Content: "旧 pprof 证据", Importance: 0.6, Source: "interview-1", CreatedAt: now.Add(-72 * time.Hour)},
		{ID: "new", Kind: KindEpisodic, Content: "新 pprof 证据", Importance: 0.9, Source: "interview-2", CreatedAt: now.Add(-time.Hour)},
		{ID: "stable", Kind: KindSemantic, Content: "目标岗位是 Go 后端", CreatedAt: now.Add(-1000 * time.Hour)},
		{ID: "rule", Kind: KindProcedure, Content: "规则也提到 pprof，但不能跨类型合并", CreatedAt: now.Add(-time.Hour)},
	}
	saveAll(t, store, entries)
	scorer := similarityFunc(func(_ context.Context, a, b Entry) (float64, error) {
		if strings.Contains(a.Content, "pprof") && strings.Contains(b.Content, "pprof") {
			return 0.96, nil
		}
		return 0.1, nil
	})
	merger := mergeFunc(func(context.Context, Entry, Entry) (string, error) {
		return "合并后的 pprof 证据", nil
	})

	report, err := RunGC(ctx, store, scorer, merger, GCOptions{
		Now: now, TTL: map[Kind]time.Duration{KindShort: 24 * time.Hour}, Commit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.BeforeEntries != 5 || report.AfterEntries != 3 || report.Expired != 1 || report.Merged != 1 {
		t.Fatalf("回收计数不符合预期: %+v", report)
	}
	if _, ok := store.Get(ctx, "expired"); ok {
		t.Fatal("到期边界上的短期记忆应被删除")
	}
	if _, ok := store.Get(ctx, "new"); ok {
		t.Fatal("重复的新记忆应被移除")
	}
	merged, ok := store.Get(ctx, "old")
	if !ok {
		t.Fatal("合并结果应保留旧 ID")
	}
	if merged.Content != "合并后的 pprof 证据" || merged.Importance != 0.9 {
		t.Fatalf("正文或重要性合并不正确: %+v", merged)
	}
	if !merged.CreatedAt.Equal(now.Add(-time.Hour)) || merged.Source != "interview-1; interview-2" {
		t.Fatalf("时间或来源合并不正确: %+v", merged)
	}
	if _, ok := store.Get(ctx, "rule"); !ok {
		t.Fatal("不同类型记忆不能因关键词相同而被合并")
	}
}

func TestRunGCDryRunDoesNotWrite(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	store := NewInMemoryStore()
	saveAll(t, store, []Entry{
		{ID: "expired", Kind: KindShort, Content: "过期", CreatedAt: now.Add(-time.Hour)},
		{ID: "a", Kind: KindEpisodic, Content: "相同事实 A", CreatedAt: now.Add(-time.Minute)},
		{ID: "b", Kind: KindEpisodic, Content: "相同事实 B", CreatedAt: now},
	})
	scorer := similarityFunc(func(context.Context, Entry, Entry) (float64, error) { return 1, nil })
	merger := mergeFunc(func(context.Context, Entry, Entry) (string, error) { return "合并事实", nil })

	report, err := RunGC(ctx, store, scorer, merger, GCOptions{
		Now: now, TTL: map[Kind]time.Duration{KindShort: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.AfterEntries != 1 || report.Expired != 1 || report.Merged != 1 {
		t.Fatalf("dry-run 报告不正确: %+v", report)
	}
	remaining, _ := store.Recall(ctx, Query{})
	if len(remaining) != 3 {
		t.Fatalf("dry-run 不应修改 Store，剩余 %d 条", len(remaining))
	}
	if got, _ := store.Get(ctx, "a"); got.Content != "相同事实 A" {
		t.Fatalf("dry-run 不应覆盖正文: %+v", got)
	}
}

func TestRunGCEmptyMergeKeepsOriginalEntries(t *testing.T) {
	ctx := context.Background()
	store := NewInMemoryStore()
	saveAll(t, store, []Entry{
		{ID: "a", Kind: KindEpisodic, Content: "A", CreatedAt: time.Now().Add(-time.Minute)},
		{ID: "b", Kind: KindEpisodic, Content: "B", CreatedAt: time.Now()},
	})
	scorer := similarityFunc(func(context.Context, Entry, Entry) (float64, error) { return 1, nil })
	merger := mergeFunc(func(context.Context, Entry, Entry) (string, error) { return "  ", nil })
	_, err := RunGC(ctx, store, scorer, merger, GCOptions{Commit: true})
	if err == nil || !strings.Contains(err.Error(), "空正文") {
		t.Fatalf("空合并结果应报错，实际为 %v", err)
	}
	remaining, _ := store.Recall(ctx, Query{})
	if len(remaining) != 2 {
		t.Fatal("合并校验失败时不应删除原始记忆")
	}
}

func TestRunGCPropagatesSimilarityError(t *testing.T) {
	store := NewInMemoryStore()
	saveAll(t, store, []Entry{{ID: "a", Content: "A"}, {ID: "b", Content: "B"}})
	want := errors.New("embedding unavailable")
	scorer := similarityFunc(func(context.Context, Entry, Entry) (float64, error) { return 0, want })
	_, err := RunGC(context.Background(), store, scorer, nil, GCOptions{})
	if !errors.Is(err, want) {
		t.Fatalf("应透传相似度错误，实际为 %v", err)
	}
}

func saveAll(t *testing.T, store *InMemoryStore, entries []Entry) {
	t.Helper()
	for _, e := range entries {
		if err := store.Save(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
}
