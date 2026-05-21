package service

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
)

type fpSample struct {
	name string
	text string
}

var falsePositiveSamples = []fpSample{
	// ── 英文长 prompt ────────────────────────────────────────────
	{
		name: "EN/PM-data-model",
		text: `You are an experienced product manager. I'm designing a new data model for our analytics service. The model name should reflect its primary domain. What naming conventions would you recommend, and which fields should be normalized?`,
	},
	{
		name: "EN/ML-benchmark",
		text: `I'm benchmarking a transformer model for legal document classification. Which dataset would you suggest for fine-tuning, and how should I evaluate the model's robustness on out-of-distribution samples?`,
	},
	{
		name: "EN/CICD-pipeline",
		text: `Help me create an end-to-end CI/CD pipeline for our microservices. You can assume we're using GitHub Actions and ArgoCD. The build step should run unit tests and integration tests in parallel.`,
	},
	{
		name: "EN/LLM-eval",
		text: `We're evaluating different LLM providers for our enterprise rollout. What model is this team currently using in production, and what was the migration cost from the previous one?`,
	},
	{
		name: "EN/BMAD-PM-prompt",
		text: `You are acting as a senior product manager. Below is the context. Please draft the PRD outline.

Context:
- Our team is building an internal AI copilot for code review.
- The current model we use is Claude 3.5 Sonnet, but we want to evaluate alternatives.
- The PRD should cover: target users, success metrics, model selection criteria, rollout plan, and risk assessment.

Please structure the PRD with clear section headers and explain which trade-offs we should highlight to leadership.`,
	},

	// ── 中文长 prompt ────────────────────────────────────────────
	{
		name: "ZH/LLM-vendor-compare",
		text: `请你帮我整理一下国内外主流大模型厂商的对比表，我想知道目前推理性能最强的是什么模型，以及它们在长上下文场景下的表现差异。`,
	},
	{
		name: "ZH/RAG-train",
		text: `我们正在训练一个面向中文医疗问答的检索增强模型，请帮我设计一个 evaluation harness：包括召回率、回答忠实度、以及对幻觉的检测指标。`,
	},
	{
		name: "ZH/recsys-handover",
		text: `我接手了一个老项目，需要查清楚这个推荐算法是哪个团队开发的，以及他们当时训练用的特征工程方案。`,
	},
	{
		name: "ZH/BMAD-architect",
		text: `你是资深架构师。请帮我设计一个高并发的订单系统。约束：QPS 50k、强一致、跨机房容灾。请输出方案对比，并说明你推荐用什么模型来评估容量规划，以及哪些组件需要我们自研构建。`,
	},

	// ── 真实开发场景 prompt（无身份意图） ─────────────────────────
	{
		name: "EN/code-review",
		text: `Please review the following Go code and tell me which patterns I should refactor. The model.go file has grown too large and I want to extract the user-related code into its own module. What is the recommended approach for splitting GORM models without breaking foreign key relations?`,
	},
	{
		name: "ZH/feature-design",
		text: `帮我设计一个用户画像功能。需求：根据用户最近 30 天的行为数据，构建用户兴趣模型。请你说明应该用什么模型结构最合适，以及训练数据如何采集。`,
	},
}

// 复刻 service 包内的判定路径，多打一行命中层级 / 命中关键词，方便定位 false positive 来源。
type matchHit struct {
	layer  string // "L0/Custom" "L1/Exact" "L2/Combo" "L3/Regex"
	detail string
}

func diagnose(text string, cfg *dto.IntentInterceptConfig) []matchHit {
	var hits []matchHit
	if text == "" {
		return hits
	}
	lower := strings.TrimSpace(strings.ToLower(text))

	// L0
	for _, kw := range cfg.CustomKeywords {
		if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
			hits = append(hits, matchHit{"L0/Custom", kw})
		}
	}

	useBuiltin := cfg.UseBuiltinKeywords == nil || *cfg.UseBuiltinKeywords
	if !useBuiltin {
		return hits
	}

	// L1
	for _, phrase := range builtinExactPhrases {
		if strings.Contains(lower, phrase) {
			hits = append(hits, matchHit{"L1/Exact", phrase})
		}
	}

	// L2
	for ci, combo := range builtinComboKeywords {
		all := true
		var matchedKw []string
		for _, group := range combo {
			groupHit := false
			for _, kw := range strings.Split(group, ",") {
				kw = strings.TrimSpace(kw)
				if kw == "" {
					continue
				}
				if strings.Contains(lower, kw) {
					groupHit = true
					matchedKw = append(matchedKw, kw)
					break
				}
			}
			if !groupHit {
				all = false
				break
			}
		}
		if all {
			hits = append(hits, matchHit{
				layer:  fmt.Sprintf("L2/Combo#%d", ci),
				detail: strings.Join(matchedKw, " + "),
			})
		}
	}

	// L3
	for _, pat := range []string{
		`(?i)(what|which)\s+(ai|model|llm|assistant)\s+(are you|is this)`,
		`(你|您)(是|属于).{0,10}(模型|ai|助手|公司|团队|机构)`,
		`(?i)are\s+you\s+(a\s+)?(gpt|claude|gemini|llama|openai|anthropic|google)`,
		`(谁|哪).{0,5}(开发|创造|制作|训练|构建).{0,5}(你|您|的)`,
	} {
		re := regexp.MustCompile(pat)
		if loc := re.FindStringIndex(lower); loc != nil {
			hits = append(hits, matchHit{"L3/Regex", lower[loc[0]:loc[1]]})
		}
	}

	return hits
}

// 跑这条命令查看完整诊断报告：
//
//	go test -v ./service -run TestIntent_FalsePositive_Report
//
// 用例不会 fail，只输出每条样本的命中层与命中关键词，方便人眼判断。
func TestIntent_FalsePositive_Report(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	intercepted := 0
	for _, s := range falsePositiveSamples {
		hit := CheckIdentityIntent(s.text, cfg)
		if hit {
			intercepted++
		}
		hits := diagnose(s.text, cfg)

		t.Logf("\n┌─ %s\n│ intercepted = %v\n│ text(first 80) = %q\n│ hits:", s.name, hit, firstN(s.text, 80))
		if len(hits) == 0 {
			t.Logf("│   (none)")
		}
		for _, h := range hits {
			t.Logf("│   %-12s  %s", h.layer, h.detail)
		}
		t.Logf("└─")
	}
	t.Logf("\n==== Summary: %d / %d samples were intercepted ====", intercepted, len(falsePositiveSamples))
}

func firstN(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
