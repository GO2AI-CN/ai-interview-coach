# 从对话流水到用户画像：Agent 画像记忆实战

面试教练已经能记住几十条事实，可第三场开场仍可能让人摸不着头脑：它知道用户错过 errgroup、改过目标岗位、提过两次面试偏好，却回答不出「这个候选人目前最该补什么」。记忆条目解决了「想起一件事」，画像要解决的是「形成稳定认识」。

上一篇完成了记忆召回，这一篇把相关事实进一步沉淀成用户画像：先定义可长期维护的 Schema，再让大模型只输出增量 Patch，最后由 Go 确定性合并。配套代码在 [ai-interview-coach](https://github.com/GO2AI-CN/ai-interview-coach) 的 `memory/profile.go`，demo 不需要 API Key。

## 一、画像不是另一份聊天摘要

聊天摘要擅长保留「这场发生了什么」，画像关心「多场之后，什么是当前仍成立的认识」。如果把滚动摘要直接当画像，旧表现、临时安排和寒暄会越积越多；如果每场让模型重写一份自由文本画像，又会出现另一种失控：上周写过的目标岗位，这周可能只是因为没被提到，就被模型顺手删掉。

更麻烦的是，自由文本很难做字段级校验。模型把「不会 pprof」改成「掌握一些调试工具」，看似更通顺，实际把可执行的薄弱点磨成了正确废话。下游出题器无法稳定判断该追问什么，也无法解释这条结论来自哪场面试。

因此，画像应当是**有结构、有证据、可增量修改的当前状态**，而不是一份越写越漂亮的传记。原始对话仍保留在短期记忆，具体事件仍进入长期记忆库；画像只保存跨会话有复用价值、并且会指导下一步行动的信息。

## 二、先定 Schema：只保留能改变行为的信息

面试教练不需要记住用户的一切。一个字段是否进入画像，可以问一句：「知道它之后，下一场面试会做得不同吗？」不能改变出题、追问或表达方式的信息，默认不收。

| 画像字段 | 保存内容 | 如何影响下一场 | 不应写入的内容 |
|---|---|---|---|
| target_role | 当前目标岗位 | 决定能力模型与题目方向 | 一次随口聊起的无关岗位 |
| experience | 最近确认的经验概述 | 控制题目深度与背景假设 | 每场重复出现的自我介绍原文 |
| skills | 能力维度、状态、判断依据 | 找出仍需追问的薄弱点 | 没有证据的「能力不错」 |
| preferences | 稳定且仍有效的交互偏好 | 调整提示、节奏与反馈方式 | 「今天只想试三题」这类临时设置 |

`skills` 不直接存一个玄学分数，而使用 `weak / improving / solid` 三态，并强制保留 `Evidence`。状态可以驱动行为，证据可以供人复核；当新证据出现时，状态能从 weak 变成 solid，而不是继续把旧短板塞给面试官。

这也是画像与第 4 篇召回结果的分工：召回负责从事件里找相关材料，画像负责保存整理后的当前结论。不能把 top-k 检索结果未经判断就覆盖进画像，否则排序波动会直接变成人格漂移。

## 三、增量 Patch：让模型提变化，不让它重写档案

生产环境中，`ProfileExtractor` 接收当前画像和本场对话，输出结构化 Patch。demo 用固定脚本模拟模型输出，接口保持不变。提示词可以这样写：

```text
你在维护模拟面试教练的用户画像。根据【本场对话】更新【当前画像】，只输出变化字段。
skills 中每个维度输出 dimension，并可带 status、evidence 或 remove。
规则：
1. 未提及的字段不要输出，不得为了格式完整重写旧画像。
2. 新证据推翻旧表现时更新同一 dimension，不新增近义维度。
3. status 只能是 weak、improving、solid；evidence 必须来自对话事实。
4. 已确认是误记的能力项用 remove；已掌握项改 solid，不要删除进步证据。
5. 临时偏好放入 remove_preferences，新增稳定偏好放入 add_preferences。
【当前画像】{{profile}}
【本场对话】{{turns}}
```

关键不是这段提示词写得多严，而是**模型永远接触不到最终写库逻辑**。它只提交意图，Go 代码负责检查状态枚举、定位能力维度、删除失效项和去重。即使模型返回一个不存在的待删维度，合并器也只把它当作无操作，不让一条幻觉拖垮整批有效更新。

为什么新增和更新不合并成「完整 Skill 覆盖」？因为覆盖仍会丢字段。Patch 中 `Status` 和 `Evidence` 使用指针：nil 表示本轮没提到，非 nil 才明确更新。这样只补充证据时，不必把旧状态重新生成一遍。

## 四、Go 实现：字段级合并，结果可重复

先看数据结构。`Profile` 是稳定状态，`ProfilePatch` 是本场变化，两者刻意分成不同类型，避免调用方把一份残缺 Patch 当成完整画像保存：

```go
// SkillPatch 的指针字段区分「未提及」与「明确更新」。
type SkillPatch struct {
	Dimension string       `json:"dimension"`
	Status    *SkillStatus `json:"status,omitempty"`
	Evidence  *string      `json:"evidence,omitempty"`
	Remove    bool         `json:"remove,omitempty"`
}

type ProfilePatch struct {
	TargetRole        *string      `json:"target_role,omitempty"`
	Experience        *string      `json:"experience,omitempty"`
	Skills            []SkillPatch `json:"skills,omitempty"`
	AddPreferences    []string     `json:"add_preferences,omitempty"`
	RemovePreferences []string     `json:"remove_preferences,omitempty"`
}
```

合并时先复制旧画像，再按 `Dimension` 建索引。已有维度只改 Patch 明确给出的字段，新维度必须带状态，删除不存在的维度则安全跳过：

```go
// 未提及的 Status 保持原值，新增维度则必须提供初始状态。
i, exists := index[dimension]
if change.Remove {
	if exists {
		next.Skills = append(next.Skills[:i], next.Skills[i+1:]...)
		rebuildSkillIndex(next.Skills, index)
	}
	continue
}
if !exists {
	if change.Status == nil {
		return Profile{}, fmt.Errorf("新增能力 %q 缺少状态", dimension)
	}
	next.Skills = append(next.Skills, Skill{Dimension: dimension})
	i = len(next.Skills) - 1
	index[dimension] = i
}
```

`cloneProfile` 还会复制切片，避免合并过程修改调用方手里的旧画像。这个细节对排障很重要：更新失败时仍能拿到更新前状态，也能把 before、patch、after 一起写入审计日志。生产落库时建议给画像加版本号，使用「读取版本 → 校验 Patch → 比较版本并写入」的方式，防止两场同时结束的会话互相覆盖。

画像最终要回到产品行为。`CoachContext` 只注入 weak 和 improving，已经 solid 的能力不再默认占用追问预算：

```go
// 已掌握项仍留在画像里，但不进入下一场的待提升上下文。
for _, skill := range p.Skills {
	if skill.Status == SkillSolid {
		continue
	}
	fmt.Fprintf(&b, "待提升：%s（%s）；依据：%s\n",
		skill.Dimension, skill.Status, skill.Evidence)
}
```

## 五、demo 实测：画像变了，旧事实没有被误删

运行 `go run ./cmd/memory-profile-demo`，初始画像包含 3 年经验、goroutine 泄漏薄弱项、一条误记的 GC 薄弱项，以及「每场只问 3 题」的临时偏好。第二场 Patch 做四件事：更新经验；把 goroutine 泄漏改为 solid 并补新证据；新增 errgroup 薄弱项；删除误记项和临时偏好。

```text
===== 合并后的稳定画像 =====
目标岗位：Go 后端工程师
经验：4 年 Go 后端经验，最近一年在做 K8s
- errgroup 并发控制 [weak] 第二场误以为 errgroup 出错不会取消其他 goroutine
- goroutine 泄漏排查 [solid] 第二场能用 pprof goroutine profile 对比定位泄漏
- 偏好：卡壳时先给提示，保留一轮思考时间

===== 下一场注入面试官的上下文 =====
待提升：errgroup 并发控制（weak）
```

注意三个结果：Patch 没提 `TargetRole`，所以旧岗位原样保留；goroutine 的进步证据没有因「不再是薄弱点」而被删除；GC 误记项被清理，下一场不会再错误追问。最终上下文聚焦 errgroup，而不是把所有历史事实重新倒给模型。

不过，维度名仍是合并键，近义表述需要在提示词、枚举维度或后续归一化中处理。例如「errgroup 并发控制」和「errgroup 使用」若不统一，就可能变成两条能力。画像 Schema 不是越自由越好，核心维度最好来自岗位能力模型，让模型选择已有维度，只有确有必要才新增。

## 六、写在最后

画像记忆的价值，不是把用户描述得更像一份简历，而是让 Agent 的下一次行动更准确。稳定 Schema 限定记什么，增量 Patch 限定怎么改，Go 合并器保证未提字段不丢、失效信息可删、状态变化有证据。三者组合起来，画像才是可维护的工程状态，而不是每轮重新生成的文学总结。

下一篇处理记忆系统的另一面：遗忘与垃圾回收。该记的东西已经留下，接下来要让过期事实退出、相似记忆合并，并给记忆膨胀装上监控指标。

如果这篇对你有帮助，欢迎点赞、在看、转发，关注「Go2AI之路」，一起用 Go 把 AI 应用做扎实。

---

*本文系 AI 辅助生成，内容已经人工核对，如有错误欢迎评论区留言指正。*
