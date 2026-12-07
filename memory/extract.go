package memory

import (
	"context"
	"errors"
	"fmt"
)

// Op 是写入决策的三种操作：新增、更新、删除。
type Op string

const (
	OpAdd    Op = "add"    // 全新事实，库里没有对应记忆
	OpUpdate Op = "update" // 同一主题有了新信息，覆盖旧内容
	OpDelete Op = "delete" // 记忆已失效或本来就是错的
)

// Decision 是 LLM 对一条记忆的处理决定。
// 要求模型输出 Reason：排障、评测、回放都靠它。
type Decision struct {
	Op       Op     // add / update / delete
	TargetID string // update/delete 的目标记忆 ID，add 时为空
	Entry    Entry  // add/update 的新内容，Kind/Content/Importance 必填
	Reason   string // 为什么这么决定
}

// Extractor 从「会话记录 + 已有记忆」中产出写入决策。
// 生产实现是一次 LLM 调用（提示词见文章），demo 用脚本实现，接口不变。
type Extractor interface {
	Extract(ctx context.Context, turns []Turn, existing []Entry) ([]Decision, error)
}

// getter 是可选能力：实现它的 Store 支持按 ID 查询，用于防幻觉校验。
type getter interface {
	Get(ctx context.Context, id string) (Entry, bool)
}

// Get 按 ID 取出一条记忆，供 Apply 校验 update/delete 的目标真实存在。
func (s *InMemoryStore) Get(_ context.Context, id string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[id]
	return e, ok
}

// Apply 把决策落到 Store。三条防御：
// 1. add 必须有内容；2. update/delete 必须带 TargetID；
// 3. Store 支持 Get 时，目标不存在直接跳过——LLM 会编造 ID，不能拿幻觉删真记忆。
func Apply(ctx context.Context, s Store, ds []Decision) error {
	for _, d := range ds {
		switch d.Op {
		case OpAdd:
			if d.Entry.Content == "" {
				return errors.New("add 决策缺少 Entry.Content")
			}
			if err := s.Save(ctx, d.Entry); err != nil {
				return err
			}
		case OpUpdate, OpDelete:
			if d.TargetID == "" {
				return fmt.Errorf("%s 决策缺少 TargetID", d.Op)
			}
			if g, ok := s.(getter); ok {
				if _, exists := g.Get(ctx, d.TargetID); !exists {
					continue // 幻觉 ID，跳过而不是报错中断整批
				}
			}
			if d.Op == OpDelete {
				if err := s.Forget(ctx, d.TargetID); err != nil {
					return err
				}
				continue
			}
			e := d.Entry // 同 ID 覆盖即更新，CreatedAt 置零由 Save 刷新为当前时间
			e.ID = d.TargetID
			if err := s.Save(ctx, e); err != nil {
				return err
			}
		default:
			return fmt.Errorf("未知操作: %q", d.Op)
		}
	}
	return nil
}
