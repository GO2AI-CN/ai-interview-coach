package memory

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SimilarityScorer 判断两条记忆能否合并，返回值约定为 0~1。
// 生产实现可复用 embedding 余弦相似度，也可以只让模型处理候选对。
type SimilarityScorer interface {
	Similarity(ctx context.Context, a, b Entry) (float64, error)
}

// MemoryMerger 只负责把两条相似记忆压缩成一句正文。
// 保留哪个 ID、删除哪个 ID、时间戳和重要性均由 Go 决定，不交给模型。
type MemoryMerger interface {
	Merge(ctx context.Context, a, b Entry) (string, error)
}

// GCOptions 控制一轮记忆回收。TTL 中未配置或小于等于 0 的类型永不自动过期。
// Commit 默认为 false：先返回审计报告，确认策略后才真正修改 Store。
type GCOptions struct {
	Now       time.Time
	TTL       map[Kind]time.Duration
	Threshold float64 // 相似度达到该值才合并；零值默认 0.92
	Commit    bool
}

// GCReport 既是一轮回收的审计记录，也是记忆膨胀监控的数据源。
type GCReport struct {
	BeforeEntries int
	AfterEntries  int
	BeforeTokens  int // 与短期记忆一致，按 rune 数保守估算
	AfterTokens   int
	Expired       int
	Merged        int
	ExpiredIDs    []string
	MergedIDs     []string // 被合并后移除的重复记忆，保留的 ID 不在此列
}

// Reduction 返回正文估算 token 的压缩比例；空记忆库返回 0。
func (r GCReport) Reduction() float64 {
	if r.BeforeTokens == 0 {
		return 0
	}
	return float64(r.BeforeTokens-r.AfterTokens) / float64(r.BeforeTokens)
}

// RunGC 先清理明确过期的记忆，再合并同类型的相似记忆。
// Dry-run 与正式执行走同一套计算，因此报告中的 After 就是提交后的结果。
func RunGC(ctx context.Context, s Store, scorer SimilarityScorer, merger MemoryMerger, opt GCOptions) (GCReport, error) {
	entries, err := s.Recall(ctx, Query{})
	if err != nil {
		return GCReport{}, err
	}
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	if opt.Threshold == 0 {
		opt.Threshold = 0.92
	}
	if opt.Threshold < 0 || opt.Threshold > 1 {
		return GCReport{}, fmt.Errorf("相似度阈值必须在 0~1 之间: %v", opt.Threshold)
	}

	report := GCReport{BeforeEntries: len(entries), BeforeTokens: memoryTokens(entries)}
	active := make([]Entry, 0, len(entries))
	for _, e := range entries {
		ttl, configured := opt.TTL[e.Kind]
		age := opt.Now.Sub(e.CreatedAt)
		if configured && ttl > 0 && age >= ttl {
			report.Expired++
			report.ExpiredIDs = append(report.ExpiredIDs, e.ID)
			if opt.Commit {
				if err := s.Forget(ctx, e.ID); err != nil {
					return GCReport{}, fmt.Errorf("删除过期记忆 %s: %w", e.ID, err)
				}
			}
			continue
		}
		active = append(active, e)
	}

	// 先处理旧记忆，新信息合并进旧 ID；ID 作为时间相同时的稳定次序。
	sort.Slice(active, func(i, j int) bool {
		if active[i].CreatedAt.Equal(active[j].CreatedAt) {
			return active[i].ID < active[j].ID
		}
		return active[i].CreatedAt.Before(active[j].CreatedAt)
	})
	kept := make([]Entry, 0, len(active))
	for _, e := range active {
		match, err := bestMatch(ctx, scorer, kept, e, opt.Threshold)
		if err != nil {
			return GCReport{}, err
		}
		if match < 0 {
			kept = append(kept, e)
			continue
		}
		if merger == nil {
			return GCReport{}, errors.New("发现相似记忆，但未配置 MemoryMerger")
		}
		content, err := merger.Merge(ctx, kept[match], e)
		if err != nil {
			return GCReport{}, fmt.Errorf("合并记忆 %s 和 %s: %w", kept[match].ID, e.ID, err)
		}
		content = strings.TrimSpace(content)
		if content == "" {
			return GCReport{}, fmt.Errorf("合并记忆 %s 和 %s 得到空正文", kept[match].ID, e.ID)
		}
		merged := mergeMetadata(kept[match], e, content)
		if opt.Commit {
			// 先保存合并结果再删重复项：即使后一步失败，也不会把两份证据都丢掉。
			if err := s.Save(ctx, merged); err != nil {
				return GCReport{}, fmt.Errorf("保存合并记忆 %s: %w", merged.ID, err)
			}
			if err := s.Forget(ctx, e.ID); err != nil {
				return GCReport{}, fmt.Errorf("删除重复记忆 %s: %w", e.ID, err)
			}
		}
		report.Merged++
		report.MergedIDs = append(report.MergedIDs, e.ID)
		kept[match] = merged
	}

	report.AfterEntries = len(kept)
	report.AfterTokens = memoryTokens(kept)
	return report, nil
}

// bestMatch 只在同类型、未过期的记忆中找最高分候选，避免把事实和规则合并。
func bestMatch(ctx context.Context, scorer SimilarityScorer, kept []Entry, e Entry, threshold float64) (int, error) {
	if scorer == nil {
		return -1, nil
	}
	match, best := -1, -1.0
	for i, candidate := range kept {
		if candidate.Kind != e.Kind {
			continue
		}
		score, err := scorer.Similarity(ctx, candidate, e)
		if err != nil {
			return -1, fmt.Errorf("比较记忆 %s 和 %s: %w", candidate.ID, e.ID, err)
		}
		if score >= threshold && score > best {
			match, best = i, score
		}
	}
	return match, nil
}

// mergeMetadata 保留旧 ID 和类型，采用最新时间、最高重要性，并保留全部来源。
func mergeMetadata(old, newer Entry, content string) Entry {
	old.Content = content
	if newer.CreatedAt.After(old.CreatedAt) {
		old.CreatedAt = newer.CreatedAt
	}
	old.Importance = clamp01(max(old.Importance, newer.Importance))
	old.Source = strings.Join(mergeStrings(nil, nil, []string{old.Source, newer.Source}), "; ")
	return old
}

func memoryTokens(entries []Entry) int {
	total := 0
	for _, e := range entries {
		total += estTokens(e.Content)
	}
	return total
}
