package memory

import (
	"context"
	"fmt"
	"strings"
)

// Turn 是一轮原始对话。
type Turn struct {
	Role string // 角色，如 interviewer / candidate
	Text string // 原始内容
}

// Summarizer 把「旧摘要 + 待压缩消息」滚动压缩成一段新摘要。
// 生产实现是一次 LLM 调用，demo 用规则实现，接口不变。
type Summarizer interface {
	Summarize(ctx context.Context, prev string, turns []Turn) (string, error)
}

// ShortTerm 短期记忆 = 滚动摘要 + 最近 N 轮原文 + 钉住的关键事实。
// 摘要负责"省"，原文负责"准"，Pinned 负责"绝对不能丢"。
type ShortTerm struct {
	Summary string   // 滚动摘要，只增不换，由 Summarizer 滚动改写
	Recent  []Turn   // 最近几轮原文，保证当前话题的上下文完整
	Pinned  []string // 钉住的关键事实，永不参与压缩（如已出题号）

	Budget        int // 短期记忆总 token 预算（估算值）
	KeepRecent    int // 每次压缩后保留的最近原文轮数
	SummaryBudget int // 滚动摘要自身的预算，超过就对摘要再做一次压缩

	sum Summarizer
}

// NewShortTerm budget 是总预算（摘要+原文+Pinned），keepRecent 是压缩后保留的原文轮数，
// summaryBudget 是滚动摘要自身的预算，传 0 表示不限制（不推荐）。
func NewShortTerm(budget, keepRecent, summaryBudget int, s Summarizer) *ShortTerm {
	return &ShortTerm{Budget: budget, KeepRecent: keepRecent, SummaryBudget: summaryBudget, sum: s}
}

// Append 追加一轮对话，超出预算时自动触发一次滚动压缩。
func (st *ShortTerm) Append(ctx context.Context, t Turn) error {
	st.Recent = append(st.Recent, t)
	if st.tokens() <= st.Budget {
		return nil
	}
	return st.compress(ctx)
}

// Pin 钉住一条关键事实：它不进摘要、不参与压缩，永远出现在上下文里。
func (st *ShortTerm) Pin(fact string) { st.Pinned = append(st.Pinned, fact) }

// compress 把最老的几轮原文滚进摘要，保留最近 KeepRecent 轮原文。
func (st *ShortTerm) compress(ctx context.Context) error {
	if len(st.Recent) <= st.KeepRecent {
		return nil // 原文已经只剩保留轮，没有可压缩的了
	}
	cut := len(st.Recent) - st.KeepRecent
	old, rest := st.Recent[:cut], st.Recent[cut:]
	summary, err := st.sum.Summarize(ctx, st.Summary, old)
	if err != nil {
		return err // 压缩失败不丢原文：Recent 保持原样，下轮再试
	}
	st.Summary, st.Recent = summary, rest

	// 滚动摘要自己也会膨胀：超过摘要预算时，对摘要单独再压一次。
	// turns 传空表示"纯压缩旧摘要"，不再合并新消息。
	if st.SummaryBudget > 0 && estTokens(st.Summary) > st.SummaryBudget {
		compressed, err := st.sum.Summarize(ctx, st.Summary, nil)
		if err == nil && estTokens(compressed) < estTokens(st.Summary) {
			st.Summary = compressed
		}
	}
	return nil
}

// Context 输出可直接拼进系统提示词的上下文块：Pinned → 摘要 → 最近原文。
func (st *ShortTerm) Context() string {
	var b strings.Builder
	for _, p := range st.Pinned {
		fmt.Fprintf(&b, "[关键事实] %s\n", p)
	}
	if st.Summary != "" {
		fmt.Fprintf(&b, "[此前摘要] %s\n", st.Summary)
	}
	for _, t := range st.Recent {
		fmt.Fprintf(&b, "%s: %s\n", t.Role, t.Text)
	}
	return b.String()
}

func (st *ShortTerm) tokens() int { return estTokens(st.Context()) }

// estTokens 粗略估算：中文按 1 字 1 token 高估，宁可保守不可超预算。
func estTokens(s string) int { return len([]rune(s)) }
