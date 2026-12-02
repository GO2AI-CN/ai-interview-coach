// 短期记忆滚动摘要 demo：模拟一场 8 轮面试对话。
// 预算只有 120 token，每追加一轮就检查是否触发滚动压缩；
// 已出的题号用 Pin 钉住，验证它永远不会被摘要吞掉。
// 摘要用规则版 stubSummarizer，不接大模型也能复现。
// 运行：go run ./cmd/memory-shortterm-demo
package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"ai-interview-coach/memory"
)

// stubSummarizer 规则版摘要器：每轮对话压成「角色+前 8 字」的片段。
// 生产环境换成一次 LLM 调用（提示词见文章），接口不变。
type stubSummarizer struct{}

func (stubSummarizer) Summarize(_ context.Context, prev string, turns []memory.Turn) (string, error) {
	if len(turns) == 0 {
		return shrinkSummary(prev), nil // turns 为空 = 纯压缩旧摘要
	}
	var parts []string
	for _, t := range turns {
		r := []rune(t.Text)
		if len(r) > 8 {
			r = r[:8]
		}
		parts = append(parts, fmt.Sprintf("%s说「%s…」", t.Role, string(r)))
	}
	if prev != "" {
		return prev + "；" + strings.Join(parts, "；"), nil
	}
	return strings.Join(parts, "；"), nil
}

// shrinkSummary 纯压缩旧摘要：只保留最后两个片段，更早的折叠成一句"已省略"。
// 模拟 LLM 二次压缩摘要的效果：体积收敛，但早期细节会丢——所以题号必须 Pin。
func shrinkSummary(prev string) string {
	parts := strings.Split(prev, "；")
	if len(parts) <= 2 {
		return prev // 已经很短，压不动了，由调用方判断是否采用
	}
	return fmt.Sprintf("更早 %d 轮已省略；%s", len(parts)-2, strings.Join(parts[len(parts)-2:], "；"))
}

func main() {
	ctx := context.Background()
	st := memory.NewShortTerm(120, 2, 60, stubSummarizer{})
	st.Pin("已出题：1.goroutine 泄漏；2.channel 选型（勿重复出题）")

	dialogue := []memory.Turn{
		{Role: "interviewer", Text: "第 1 题：说说 goroutine 泄漏的常见场景？提示：从 channel 和 select 入手"},
		{Role: "candidate", Text: "channel 没关闭会泄漏，还有 for 里起 goroutine 没有退出条件也会"},
		{Role: "interviewer", Text: "追问：如果生产者比消费者快，channel 缓冲又满了，会发生什么？"},
		{Role: "candidate", Text: "会阻塞……然后，呃，可能就泄漏了吧"},
		{Role: "interviewer", Text: "第 2 题：有缓冲和无缓冲 channel 分别适合什么场景？举一个你项目里的例子"},
		{Role: "candidate", Text: "无缓冲适合同步交接，比如两个 goroutine 之间传递任务结果"},
		{Role: "interviewer", Text: "你提到了任务结果，那 errgroup 和普通 WaitGroup 的区别是什么？"},
		{Role: "candidate", Text: "errgroup 会把第一个 error 返回，还能用 context 取消其他 goroutine"},
	}

	for i, t := range dialogue {
		before := st.Summary
		if err := st.Append(ctx, t); err != nil {
			log.Fatal(err)
		}
		mark := ""
		if st.Summary != before {
			mark = "  ← 触发滚动压缩"
		}
		fmt.Printf("第 %d 轮后：上下文 %d token%s\n", i+1, len([]rune(st.Context())), mark)
	}

	fmt.Println("\n===== 最终拼进提示词的上下文 =====")
	fmt.Print(st.Context())
}
