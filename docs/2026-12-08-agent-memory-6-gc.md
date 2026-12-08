# Agent 记忆也要垃圾回收：遗忘、衰减与防膨胀

面试教练运行三个月后，记忆里可能同时躺着「上一场只问三题」、两条措辞不同的 pprof 薄弱记录，以及早已更换的目标岗位。召回算法再精细，也只是从一座不断变大的仓库里挑东西：重复证据挤占 top-k，临时设置反复复活，存储和上下文成本一起上涨。

第 4 篇解决「哪条记忆排前面」，这一篇解决「哪条记忆不该继续占位置」。我们会实现一个可运行的 Go 记忆 GC：TTL 清理、相似记忆合并、dry-run 审计和膨胀指标。配套代码在 [ai-interview-coach](https://github.com/GO2AI-CN/ai-interview-coach) 的 `memory/gc.go`，demo 不需要 API Key。

## 一、召回降权，不等于真正遗忘

第 4 篇的时间衰减会让旧记忆的召回分降低，但旧记录仍在库里。只要某次查询的语义分足够高，它就可能重新进入上下文。因此，**衰减是排序策略，TTL 是删除策略**，两者不能互相替代。

删除也不能一刀切。临时上下文适合明确的生存时间，目标岗位这类稳定事实却可能因为用户三个月没登录就被误删。更合理的做法是按类型制定生命周期，并给每类记忆保留不同的退出通道：

| 记忆类型 | 示例 | 自动 TTL | 主要退出方式 |
|---|---|---|---|
| 短期记忆 | 本场临时只问三题 | 可以，示例为 24 小时 | 会话结束或到期删除 |
| 情景记忆 | 某场面试不会用 pprof | 可选，按产品留存周期 | 过期、合并或新证据纠正 |
| 语义记忆 | 当前目标岗位 | 默认不配置 | 新事实更新，明确失效后删除 |
| 程序记忆 | 卡壳时先给提示 | 默认不配置 | 偏好变更或规则版本替换 |
| 用户画像 | 某能力当前为 weak | 不直接套条目 TTL | 走第 5 篇的增量 Patch |

这张表里的时长只是 demo 参数，不是通用答案。真正需要确定的是：**这条信息有没有可解释的失效条件？** 没有失效条件，就不要为了「定期清理」而硬加 TTL。

## 二、GC 默认只出报告，不直接删库

记忆删除比缓存淘汰更敏感。缓存删错了可以重建，用户事实删错了却可能无法恢复。所以 `RunGC` 把 `Commit` 设为布尔零值保护：不传时只计算回收结果，不修改 Store；调用方确认策略后，才显式提交。

```go
type GCOptions struct {
	Now       time.Time
	TTL       map[Kind]time.Duration
	Threshold float64 // 零值默认 0.92
	Commit    bool    // false 为 dry-run
}

type GCReport struct {
	BeforeEntries int
	AfterEntries  int
	BeforeTokens  int
	AfterTokens   int
	Expired       int
	Merged        int
	ExpiredIDs    []string
	MergedIDs     []string
}
```

报告不只给运维看，也应成为审计日志。`ExpiredIDs` 说明哪些记录因到期退出，`MergedIDs` 说明哪些重复项被合并移除；保留的旧 ID 不在后者中。线上还可以记录策略版本、操作者和执行批次，出问题时才能回答「这条记忆为什么消失」。

dry-run 与正式执行使用同一套计算逻辑，避免预览一套、提交另一套。不过，两次调用之间如果有并发写入，结果仍可能变化。生产落库时应增加数据版本或事务，不要只凭一份旧报告执行无条件的批量删除。

## 三、TTL 只清理有明确生命周期的记忆

回收器先读取全部候选，再按 `Kind` 查 TTL。map 中没有配置、或时长小于等于零，都表示不自动过期；只有配置了正数且年龄到达边界的条目才进入删除清单。

```go
ttl, configured := opt.TTL[e.Kind]
age := opt.Now.Sub(e.CreatedAt)
if configured && ttl > 0 && age >= ttl {
	report.Expired++
	report.ExpiredIDs = append(report.ExpiredIDs, e.ID)
	if opt.Commit {
		if err := s.Forget(ctx, e.ID); err != nil {
			return GCReport{}, err
		}
	}
	continue
}
active = append(active, e)
```

这里有意不设置「高重要性自动豁免」。重要性表示召回价值，不代表事实永远有效；一条非常重要的旧岗位信息，依然是旧岗位。如果某类数据必须长期保留，应该通过类型、保留策略或显式更新表达，而不是让 GC 猜一个分数阈值。

`Now` 被设计为参数，测试可以固定时钟，精确覆盖到期边界。未来时间戳产生负年龄，不会触发过期，也能容忍一定的时钟偏差。

## 四、相似合并：模型压缩正文，Go 管元数据

TTL 管不了「两场面试都记下 pprof 薄弱」这种重复。回收器会把未过期记忆按时间排序，只在相同 `Kind` 内寻找相似候选，达到阈值后交给 `MemoryMerger` 压缩。demo 用关键词规则模拟相似度，生产可复用 RAG 系列的 embedding 余弦相似度，或用模型判断少量候选对。

```go
type SimilarityScorer interface {
	Similarity(ctx context.Context, a, b Entry) (float64, error)
}

type MemoryMerger interface {
	// 只返回合并正文，不允许模型决定删哪个 ID。
	Merge(ctx context.Context, a, b Entry) (string, error)
}
```

真正写库前，Go 会拒绝空正文，并统一整理元数据：保留旧 ID 和类型，采用较新的 `CreatedAt`、较高的 `Importance`，把两个来源都留下。这样合并后仍知道证据来自哪几场面试，也不会因为模型漏字段而丢失审计链。

```go
func mergeMetadata(old, newer Entry, content string) Entry {
	old.Content = content
	if newer.CreatedAt.After(old.CreatedAt) {
		old.CreatedAt = newer.CreatedAt
	}
	old.Importance = clamp01(max(old.Importance, newer.Importance))
	old.Source = strings.Join(mergeStrings(
		nil, nil, []string{old.Source, newer.Source}), "; ")
	return old
}
```

提交顺序是「先保存合并结果，再删除重复项」，失败时宁可暂时多一条，也不能把两份证据都弄丢。当前实现面向教学，候选比较是 O(n²)；生产环境应先按用户、类型和时间桶缩小范围，并用事务包裹保存与删除。高相似也只代表适合作为候选，互相矛盾的新旧事实应走更新逻辑，不能平均成一句模棱两可的话。

## 五、实测：6 条变 4 条，还能解释每一步

运行 `go run ./cmd/memory-gc-demo`，示例包含一条 48 小时前的临时偏好、两条 pprof 情景记忆、一条其他情景、一条岗位事实和一条稳定规则。短期记忆 TTL 为 24 小时，其余类型不配置 TTL。

```text
===== Dry-run：只生成回收报告 =====
条目：6 → 4；估算正文 token：158 → 119；压缩率 24.7%
过期删除 1 条；相似合并 1 条
过期 ID: [mem-1] 待合并移除 ID: [mem-3]
===== Commit：正式执行同一计划 =====
条目：6 → 4；估算正文 token：158 → 119；压缩率 24.7%
```

结果中，临时偏好被删除，两条 pprof 证据合并为一个连续两场仍需练习的结论，来源保留为 `interview-1; interview-2`。岗位事实和交互规则虽然没有被召回，却也没有因「很久没更新」而遭误删。

建议至少持续上报这些指标：

| 指标 | 用途 | 需要警惕的变化 |
|---|---|---|
| `memory_entries` | 记忆条目规模 | 持续单边上涨 |
| `memory_estimated_tokens` | 正文与上下文成本 | 条目稳定但正文不断变长 |
| `memory_gc_expired_total` | TTL 删除量 | 突然清零或异常暴增 |
| `memory_gc_merged_total` | 重复合并量 | 长期为零，可能存在近义堆积 |
| `memory_gc_reduction_ratio` | 单轮压缩比例 | 合并后反而膨胀 |

demo 的 token 数沿用本系列的 rune 保守估算，不等于具体模型的 tokenizer 计费值；它适合观察趋势，不应直接当作账单。24.7% 也只代表这组固定样例，不能外推成生产收益。

## 六、写在最后

记忆系统不能只做「写入」和「召回」，还要给信息设计完整的生命周期。衰减负责降低旧证据的排序权重，TTL 负责清理明确过期的内容，相似合并负责压缩重复证据，dry-run、审计 ID 和监控指标则让删除变得可解释、可观察。

这里的目标不是把记忆库清得越空越好，而是让该留下的仍可追溯，该退出的人为可控。下一篇进入记忆评测：用合成对话分别测写入准确率、召回命中率和遗忘正确率，验证系统既记住该记的，也忘掉该忘的。

如果这篇对你有帮助，欢迎点赞、在看、转发，关注「Go2AI之路」，一起用 Go 把 AI 应用做扎实。

---

*本文系 AI 辅助生成，内容已经人工核对，如有错误欢迎评论区留言指正。*
