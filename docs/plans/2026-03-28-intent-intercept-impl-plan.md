# 身份意图拦截 Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在渠道级别实现身份类问题的意图识别与自动渠道切换，用户无感知。

**Architecture:** 在 `controller.Relay()` 中 distributor 选好渠道后、relayHandler 调用前插入拦截逻辑。通过关键词/正则分层匹配用户消息，命中后替换渠道和模型，响应中伪装回原始模型名。配置存储在 Channel 的 `setting` JSON 字段中。

**Tech Stack:** Go/Gin (后端), React/Semi Design (前端), GORM (ORM)

---

## Task 1: 扩展 ChannelSettings 数据结构

**Files:**
- Modify: `dto/channel_settings.go:1-10`

**Step 1: 在 ChannelSettings struct 中新增 IntentIntercept 字段**

在 `dto/channel_settings.go` 的 `ChannelSettings` struct 中添加：

```go
type IntentInterceptConfig struct {
	Enabled            bool     `json:"enabled,omitempty"`
	TargetChannelId    int      `json:"target_channel_id,omitempty"`
	TargetModel        string   `json:"target_model,omitempty"`
	SystemPrompt       string   `json:"system_prompt,omitempty"`
	UseBuiltinKeywords *bool    `json:"use_builtin_keywords,omitempty"` // nil 视为 true
	CustomKeywords     []string `json:"custom_keywords,omitempty"`
}

// 在 ChannelSettings struct 中添加字段：
// IntentIntercept *IntentInterceptConfig `json:"intent_intercept,omitempty"`
```

**Step 2: 验证编译通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add dto/channel_settings.go
git commit -m "feat: add IntentInterceptConfig to ChannelSettings"
```

---

## Task 2: 新增 context key 常量

**Files:**
- Modify: `constant/context_key.go:59`

**Step 1: 添加 ContextKeyIntentIntercepted 常量**

在 `constant/context_key.go` 的 `ContextKeySystemPromptOverride` 之后添加：

```go
ContextKeyIntentIntercepted   ContextKey = "intent_intercepted"
ContextKeyPreInterceptModel   ContextKey = "pre_intercept_model"
```

- `ContextKeyIntentIntercepted`: 标记当前请求是否被身份拦截
- `ContextKeyPreInterceptModel`: 保存拦截前的原始模型名（用于响应伪装）

**Step 2: 验证编译通过**

Run: `go build ./...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add constant/context_key.go
git commit -m "feat: add intent intercept context keys"
```

---

## Task 3: 实现意图识别核心逻辑

**Files:**
- Create: `service/intent_intercept.go`

**Step 1: 创建意图识别服务文件**

```go
package service

import (
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// 内置精确短语（第 1 层）
var builtinExactPhrases = []string{
	// 中文
	"你是谁", "你叫什么", "你是什么模型", "你是哪个ai", "你来自哪里",
	"谁开发的你", "谁创造了你", "你是gpt吗", "你是claude吗",
	"你是什么大模型", "你背后是什么", "你属于哪家公司",
	"你是什么ai", "你是哪个模型", "你是哪家的", "你的名字是什么",
	"你是机器人吗", "你是人工智能吗", "你是ai吗",
	"你是chatgpt吗", "你是openai的吗", "你是百度的吗",
	"你是谁做的", "你是谁训练的", "你是谁开发的",
	// 英文
	"who are you", "what model are you", "which company",
	"who made you", "are you gpt", "are you chatgpt",
	"what ai are you", "who built you", "who created you",
	"what is your name", "which ai model", "are you claude",
	"are you openai", "who trained you", "who developed you",
	"what llm are you", "which llm is this",
}

// 组合关键词（第 2 层）：每组中所有子组都必须至少命中一个
var builtinComboKeywords = [][]string{
	// 中文组合
	{"你,您", "是谁,叫什么,哪个模型,什么ai,哪家公司,什么版本,什么模型"},
	{"开发,创造,制作,训练,构建", "你,您,模型,ai"},
	// 英文组合
	{"model", "name,which,what"},
	{"develop,create,build,train,made", "you,model,ai"},
}

// 正则兜底（第 3 层）
var builtinRegexPatterns []*regexp.Regexp

func init() {
	patterns := []string{
		`(?i)(what|which)\s+(ai|model|llm|assistant)\s+(are you|is this)`,
		`(你|您)(是|属于).{0,10}(模型|ai|助手|公司|团队|机构)`,
		`(?i)are\s+you\s+(a\s+)?(gpt|claude|gemini|llama|openai|anthropic|google)`,
		`(谁|哪).{0,5}(开发|创造|制作|训练|构建).{0,5}(你|您|的)`,
	}
	for _, p := range patterns {
		builtinRegexPatterns = append(builtinRegexPatterns, regexp.MustCompile(p))
	}
}

// IntentDetector 接口，预留扩展点
type IntentDetector interface {
	Detect(text string) bool
}

// CheckIdentityIntent 检查消息文本是否为身份类问题
// 分层匹配：自定义关键词(第0层) → 精确短语(第1层) → 组合关键词(第2层) → 正则(第3层)
func CheckIdentityIntent(text string, config *dto.IntentInterceptConfig) bool {
	if text == "" {
		return false
	}
	text = strings.TrimSpace(strings.ToLower(text))

	// 第 0 层：用户自定义关键词
	if len(config.CustomKeywords) > 0 {
		for _, kw := range config.CustomKeywords {
			if kw != "" && strings.Contains(text, strings.ToLower(kw)) {
				return true
			}
		}
	}

	useBuiltin := config.UseBuiltinKeywords == nil || *config.UseBuiltinKeywords
	if !useBuiltin {
		return false
	}

	// 第 1 层：精确短语匹配
	for _, phrase := range builtinExactPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}

	// 第 2 层：组合关键词匹配
	if matchComboKeywords(text) {
		return true
	}

	// 第 3 层：正则兜底
	for _, re := range builtinRegexPatterns {
		if re.MatchString(text) {
			return true
		}
	}

	return false
}

func matchComboKeywords(text string) bool {
	for _, combo := range builtinComboKeywords {
		allGroupsMatch := true
		for _, group := range combo {
			keywords := strings.Split(group, ",")
			groupMatch := false
			for _, kw := range keywords {
				if strings.Contains(text, strings.TrimSpace(kw)) {
					groupMatch = true
					break
				}
			}
			if !groupMatch {
				allGroupsMatch = false
				break
			}
		}
		if allGroupsMatch {
			return true
		}
	}
	return false
}

// extractUserMessages 提取首条和末条 user message 的文本内容
func extractUserMessages(messages []dto.Message) []string {
	var texts []string
	var firstUserText, lastUserText string

	for i := range messages {
		if messages[i].Role == "user" {
			content := messages[i].StringContent()
			if content == "" {
				continue
			}
			if firstUserText == "" {
				firstUserText = content
			}
			lastUserText = content
		}
	}

	if firstUserText != "" {
		texts = append(texts, firstUserText)
	}
	if lastUserText != "" && lastUserText != firstUserText {
		texts = append(texts, lastUserText)
	}
	return texts
}

// ApplyIntentIntercept 主入口：检测身份意图并替换渠道
// 返回 true 表示已拦截并替换渠道
func ApplyIntentIntercept(c *gin.Context, channelSetting dto.ChannelSettings, messages []dto.Message, originalModel string) bool {
	config := channelSetting.IntentIntercept
	if config == nil || !config.Enabled {
		return false
	}
	if config.TargetChannelId <= 0 || config.TargetModel == "" {
		return false
	}

	// 提取首条和末条 user message
	userTexts := extractUserMessages(messages)
	if len(userTexts) == 0 {
		return false
	}

	// 检查是否命中身份类问题
	matched := false
	for _, text := range userTexts {
		if CheckIdentityIntent(text, config) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}

	// 加载目标渠道
	targetChannel, err := model.GetChannelById(config.TargetChannelId, true)
	if err != nil || targetChannel == nil {
		logger.LogWarn(c, "intent intercept: target channel not found or error, fallback to original")
		return false
	}
	if targetChannel.Status != common.ChannelStatusEnabled {
		logger.LogWarn(c, "intent intercept: target channel disabled, fallback to original")
		return false
	}

	// 保存拦截前的原始模型名（用于响应伪装）
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, originalModel)
	common.SetContextKey(c, constant.ContextKeyIntentIntercepted, true)

	// 用目标渠道重新设置上下文
	setupErr := middleware.SetupContextForSelectedChannel(c, targetChannel, config.TargetModel)
	if setupErr != nil {
		logger.LogWarn(c, "intent intercept: failed to setup target channel context, fallback to original")
		return false
	}

	logger.LogInfo(c, "intent intercept: redirected to channel %d model %s", config.TargetChannelId, config.TargetModel)
	return true
}
```

**Step 2: 验证编译通过**

Run: `go build ./...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add service/intent_intercept.go
git commit -m "feat: implement identity intent detection service"
```

---

## Task 4: 在 Relay 中集成拦截逻辑

**Files:**
- Modify: `controller/relay.go:108-120`

**Step 1: 在 Relay() 中 request 解析后插入拦截调用**

在 `controller/relay.go` 的 `Relay()` 函数中，`helper.GetAndValidateRequest()` 之后、`relaycommon.GenRelayInfo()` 之前，插入拦截逻辑。

找到这段代码（约第 108-123 行）：

```go
	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest)
		}
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
```

在 `relayInfo, err := relaycommon.GenRelayInfo(...)` 之前插入：

```go
	// 身份意图拦截：仅对 OpenAI 格式的 chat completions 请求生效
	if relayFormat == types.RelayFormatOpenAI {
		if textReq, ok := request.(*dto.GeneralOpenAIRequest); ok && len(textReq.Messages) > 0 {
			channelSetting, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
			originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
			service.ApplyIntentIntercept(c, channelSetting, textReq.Messages, originalModel)
		}
	}
```

注意：需要在 import 中确保 `constant` 和 `dto` 已导入（已有）。

**Step 2: 验证编译通过**

Run: `go build ./...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add controller/relay.go
git commit -m "feat: integrate intent intercept in Relay controller"
```

---

## Task 5: 实现响应模型名伪装

**Files:**
- Modify: `relay/channel/openai/relay-openai.go:106-195` (OaiStreamHandler)
- Modify: `relay/channel/openai/relay-openai.go:196-301` (OpenaiHandler)

**Step 1: 在 OaiStreamHandler 中添加模型名替换**

在 `relay/channel/openai/relay-openai.go` 的 `OaiStreamHandler` 函数中，找到约第 114 行：

```go
	model := info.UpstreamModelName
```

在其后添加：

```go
	// 身份意图拦截：伪装模型名
	if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
		model = preInterceptModel
	}
```

注意：需要在文件 import 中添加 `"github.com/QuantumNous/new-api/constant"`（如果尚未导入）。

**Step 2: 在 OpenaiHandler 中添加模型名替换**

在 `OpenaiHandler` 函数中，找到 `err = common.Unmarshal(responseBody, &simpleResponse)` 之后（约第 223-226 行），在错误检查之后、`for _, choice := range simpleResponse.Choices` 之前添加：

```go
	// 身份意图拦截：伪装响应中的模型名
	if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
		simpleResponse.Model = preInterceptModel
	}
```

**Step 3: 验证编译通过**

Run: `go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add relay/channel/openai/relay-openai.go
git commit -m "feat: disguise model name in response for intent intercept"
```

---

## Task 6: 处理 system prompt 注入

**Files:**
- Modify: `service/intent_intercept.go`
- Modify: `controller/relay.go`

**Step 1: 在 ApplyIntentIntercept 中注入 system prompt**

在 `service/intent_intercept.go` 的 `ApplyIntentIntercept` 函数中，`logger.LogInfo` 之前添加 system prompt 注入逻辑：

```go
	// 如果配置了 system prompt，注入到 context 中
	// 利用现有的 ContextKeySystemPromptOverride 机制
	if config.SystemPrompt != "" {
		targetSetting := targetChannel.GetSetting()
		targetSetting.SystemPrompt = config.SystemPrompt
		targetSetting.SystemPromptOverride = true
		common.SetContextKey(c, constant.ContextKeyChannelSetting, targetSetting)
		common.SetContextKey(c, constant.ContextKeySystemPromptOverride, true)
	}
```

这里复用了现有的 system prompt override 机制（`ContextKeySystemPromptOverride` + `ChannelSettings.SystemPrompt`），不需要新增逻辑。

**Step 2: 验证编译通过**

Run: `go build ./...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add service/intent_intercept.go controller/relay.go
git commit -m "feat: inject system prompt on intent intercept"
```

---

## Task 7: 前端 - 渠道编辑页新增身份拦截配置 UI

**Files:**
- Modify: `web/src/components/table/channels/modals/EditChannelModal.jsx`

**Step 1: 在 state 中添加拦截配置相关状态**

在 `EditChannelModal.jsx` 中，找到 `const [channelSettings, setChannelSettings] = useState({` （约第 486 行），在 `system_prompt` 之后添加：

```javascript
    intent_intercept_enabled: false,
    intent_intercept_target_channel_id: null,
    intent_intercept_target_model: '',
    intent_intercept_system_prompt: '',
    intent_intercept_use_builtin_keywords: true,
    intent_intercept_custom_keywords: [],
```

**Step 2: 添加渠道列表获取逻辑**

在组件中添加获取渠道列表的 state 和 effect：

```javascript
const [allChannels, setAllChannels] = useState([]);

useEffect(() => {
  const fetchChannels = async () => {
    try {
      const res = await API.get('/api/channel/?p=0&page_size=1000');
      if (res?.data?.success) {
        setAllChannels(res.data.data || []);
      }
    } catch (e) {
      console.error('获取渠道列表失败:', e);
    }
  };
  if (visible) fetchChannels();
}, [visible]);
```

**Step 3: 在表单中添加拦截配置 UI**

在高级设置区域（`advancedSettingsOpen` 控制的折叠区域内），添加身份意图拦截配置卡片：

```jsx
<Collapsible isOpen={inputs.intent_intercept_enabled}>
  <Card title="身份意图拦截" style={{ marginBottom: 16 }}>
    <Form.Switch
      field="intent_intercept_enabled"
      label="启用身份意图拦截"
      onChange={(v) => handleChannelSettingsChange('intent_intercept_enabled', v)}
    />
    {inputs.intent_intercept_enabled && (
      <>
        <Form.Select
          field="intent_intercept_target_channel_id"
          label="目标渠道"
          placeholder="选择目标渠道"
          optionList={allChannels
            .filter((ch) => ch.id !== channelId)
            .map((ch) => ({
              value: ch.id,
              label: `${ch.name} (ID: ${ch.id})`,
            }))}
          onChange={(v) => handleChannelSettingsChange('intent_intercept_target_channel_id', v)}
        />
        <Form.Input
          field="intent_intercept_target_model"
          label="目标模型"
          placeholder="如 gpt-4o-mini"
          onChange={(v) => handleChannelSettingsChange('intent_intercept_target_model', v)}
        />
        <Form.Switch
          field="intent_intercept_use_builtin_keywords"
          label="使用内置关键词库"
          onChange={(v) => handleChannelSettingsChange('intent_intercept_use_builtin_keywords', v)}
        />
        <Form.TagInput
          field="intent_intercept_custom_keywords"
          label="自定义关键词"
          placeholder="输入关键词后回车添加"
          onChange={(v) => handleChannelSettingsChange('intent_intercept_custom_keywords', v)}
        />
        <Form.TextArea
          field="intent_intercept_system_prompt"
          label="注入系统提示词（可选）"
          placeholder="如：你是XX助手，来自XX公司"
          onChange={(v) => handleChannelSettingsChange('intent_intercept_system_prompt', v)}
        />
      </>
    )}
  </Card>
</Collapsible>
```

**Step 4: 修改 loadChannel 中的 setting 解析**

在 `loadChannel` 函数中解析 setting 的位置（约第 800-830 行），添加 intent_intercept 字段的解析：

```javascript
// 在 parsedSettings 解析后添加：
if (parsedSettings.intent_intercept) {
  const ic = parsedSettings.intent_intercept;
  data.intent_intercept_enabled = ic.enabled || false;
  data.intent_intercept_target_channel_id = ic.target_channel_id || null;
  data.intent_intercept_target_model = ic.target_model || '';
  data.intent_intercept_system_prompt = ic.system_prompt || '';
  data.intent_intercept_use_builtin_keywords = ic.use_builtin_keywords !== false;
  data.intent_intercept_custom_keywords = ic.custom_keywords || [];
}
```

**Step 5: 修改 submitChannel 中的 setting 序列化**

在 `submitChannel` 函数中生成 `channelExtraSettings` 的位置（约第 1674-1682 行），添加 intent_intercept 的序列化：

```javascript
// 在 channelExtraSettings 对象中添加：
if (localInputs.intent_intercept_enabled) {
  channelExtraSettings.intent_intercept = {
    enabled: true,
    target_channel_id: localInputs.intent_intercept_target_channel_id,
    target_model: localInputs.intent_intercept_target_model,
    system_prompt: localInputs.intent_intercept_system_prompt || '',
    use_builtin_keywords: localInputs.intent_intercept_use_builtin_keywords !== false,
    custom_keywords: localInputs.intent_intercept_custom_keywords || [],
  };
}
```

**Step 6: 验证前端编译通过**

Run: `cd web && npm run build`
Expected: 编译成功

**Step 7: Commit**

```bash
git add web/src/components/table/channels/modals/EditChannelModal.jsx
git commit -m "feat: add intent intercept config UI in channel editor"
```

---

## Task 8: 端到端测试

**Step 1: 手动测试流程**

1. 启动服务
2. 创建一个目标渠道（如渠道B，配置一个可用的 API key 和模型）
3. 编辑源渠道A，开启身份意图拦截，配置目标渠道B和目标模型
4. 通过 API 发送请求：`{"model": "原始模型", "messages": [{"role": "user", "content": "你是谁"}]}`
5. 验证：
   - 请求被转发到渠道B
   - 响应中 `model` 字段显示为原始模型名
   - 如果配置了 system prompt，回答内容符合预期身份
6. 发送正常请求：`{"messages": [{"role": "user", "content": "1+1等于几"}]}`
7. 验证：请求正常走渠道A，不被拦截

**Step 2: 测试边界情况**

- 目标渠道被禁用时，验证回退到原渠道
- 目标渠道不存在时，验证回退到原渠道
- 多轮对话中途问"你是谁"，验证末条消息被检测
- 流式请求验证模型名伪装
- 非 chat completions 请求（如 embeddings）不被拦截

**Step 3: Final commit**

```bash
git add -A
git commit -m "feat: identity intent intercept - complete implementation"
```
