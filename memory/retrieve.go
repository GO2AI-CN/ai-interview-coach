package memory

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"
)

// SemanticScorer 给出查询与一条记忆的语义相关度，返回值约定为 0~1。
// 生产实现可复用 RAG 系列的 embedding + 余弦相似度；demo 用脚本分数。
type SemanticScorer interface {
	Score(ctx context.Context, query string, e Entry) (float64, error)
}

// ScoreWeights 是召回排序的三路权重，无需和为 1，Retrieve 会归一化。
type ScoreWeights struct {
	Semantic   float64 // 语义相关度：这条记忆能不能回答当前问题
	Recency    float64 // 时间新鲜度：越久远的记忆权重越低
	Importance float64 // 写入时评估的重要性：关键事实不被时间轻易淹没
}

// RetrieveOptions 控制候选类型、衰减速度、过滤阈值与返回条数。
type RetrieveOptions struct {
	Kinds    []Kind        // 候选记忆类型；空表示不限
	Now      time.Time     // 计算年龄用的当前时间；零值取 time.Now()
	HalfLife time.Duration // 半衰期；<=0 默认 30 天
	Weights  ScoreWeights  // 全零时使用 0.55/0.25/0.20
	MinScore float64       // 总分低于该值的记忆不进入上下文
	Limit    int           // 最多返回条数；<=0 默认 5
}

// ScoredEntry 保留三路分数，便于解释排序结果和调参。
type ScoredEntry struct {
	Entry
	SemanticScore float64
	RecencyScore  float64
	FinalScore    float64
}

// Retrieve 先取候选，再按「语义 × 新鲜度 × 重要性」的加权和排序。
// 注意候选查询不带 Text：不能先用精确包含把语义相近但措辞不同的记忆滤掉。
func Retrieve(ctx context.Context, s Store, scorer SemanticScorer, query string, opt RetrieveOptions) ([]ScoredEntry, error) {
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	if opt.HalfLife <= 0 {
		opt.HalfLife = 30 * 24 * time.Hour
	}
	if opt.Limit <= 0 {
		opt.Limit = 5
	}
	weights := normalizeWeights(opt.Weights)

	candidates, err := s.Recall(ctx, Query{Kinds: opt.Kinds})
	if err != nil {
		return nil, err
	}
	scored := make([]ScoredEntry, 0, len(candidates))
	for _, e := range candidates {
		semantic, err := scorer.Score(ctx, query, e)
		if err != nil {
			return nil, fmt.Errorf("计算记忆 %s 的语义分: %w", e.ID, err)
		}
		age := opt.Now.Sub(e.CreatedAt)
		if age < 0 {
			age = 0 // 时钟偏差产生的未来记忆按刚写入处理
		}
		recency := math.Pow(0.5, float64(age)/float64(opt.HalfLife))
		importance := clamp01(e.Importance)
		total := weights.Semantic*clamp01(semantic) + weights.Recency*recency + weights.Importance*importance
		if total < opt.MinScore {
			continue
		}
		scored = append(scored, ScoredEntry{Entry: e, SemanticScore: semantic,
			RecencyScore: recency, FinalScore: total})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].FinalScore == scored[j].FinalScore {
			return scored[i].CreatedAt.After(scored[j].CreatedAt)
		}
		return scored[i].FinalScore > scored[j].FinalScore
	})
	if len(scored) > opt.Limit {
		scored = scored[:opt.Limit]
	}
	return scored, nil
}

func normalizeWeights(w ScoreWeights) ScoreWeights {
	if w.Semantic < 0 {
		w.Semantic = 0
	}
	if w.Recency < 0 {
		w.Recency = 0
	}
	if w.Importance < 0 {
		w.Importance = 0
	}
	sum := w.Semantic + w.Recency + w.Importance
	if sum == 0 {
		return ScoreWeights{Semantic: 0.55, Recency: 0.25, Importance: 0.20}
	}
	w.Semantic /= sum
	w.Recency /= sum
	w.Importance /= sum
	return w
}

func clamp01(v float64) float64 {
	return math.Max(0, math.Min(1, v))
}
