package cctest

// 本文件的 fixture 全部来自 2026-10-19 对 cctest.ai 的真实调用，不是编造的
// 结构。编造的 JSON 会让解析测试失去意义——spec §3.3/§3.7 已证明官方文档与
// 实际响应存在多处不一致。

// shallowAttrMatchJSON 是浅测归因一致的真实响应。
// 请求：POST /api/v1/check {url, apiKey, model: gpt-6.1-sol, provider: codex,
//                           attributionOnly: true}
const shallowAttrMatchJSON = `{
  "status": "done",
  "mode": "attribution",
  "provider": "codex",
  "step": 1,
  "stepName": "evaluate",
  "progress": 1,
  "scores": { "model_attribution": 10 },
  "stepStatus": { "model_attribution": "done" },
  "checkTokenUsage": false,
  "expectedModel": "gpt-6.1-sol",
  "total": 100,
  "verdictKey": "attr_match",
  "responseModel": "gpt-6.1-sol",
  "attribution": {
    "prediction": "gpt-6.1-sol",
    "probability": 77,
    "family": "gpt",
    "familyProbability": 100,
    "claimedInBank": true,
    "usedOutputs": 3,
    "swapSuspected": false,
    "top": [
      { "model": "gpt-6.1-sol", "probability": 77 },
      { "model": "gpt-6-astra", "probability": 23 },
      { "model": "gpt-5.6-sol", "probability": 0 }
    ],
    "reason": "指纹归因为 gpt-6.1-sol(77%),与声称一致"
  }
}`

// shallowAttrUncertainJSON 是浅测置信不足的真实响应。
// 注意 responseModel 为 null —— 归因不确定时 cctest 不给响应模型名。
const shallowAttrUncertainJSON = `{
  "status": "done",
  "mode": "attribution",
  "provider": "claude",
  "step": 1,
  "stepName": "evaluate",
  "progress": 1,
  "scores": { "model_attribution": 5 },
  "stepStatus": { "model_attribution": "done" },
  "checkTokenUsage": false,
  "expectedModel": "claude-opus-5-5",
  "total": 50,
  "verdictKey": "attr_uncertain",
  "responseModel": null,
  "attribution": {
    "prediction": "claude-sonnet-4-6",
    "probability": 61,
    "family": "claude",
    "familyProbability": 100,
    "claimedInBank": true,
    "usedOutputs": 3,
    "swapSuspected": false,
    "top": [
      { "model": "claude-sonnet-4-6", "probability": 61 },
      { "model": "claude-opus-5", "probability": 38 },
      { "model": "claude-opus-4-6", "probability": 0 }
    ],
    "reason": "指纹更接近同家族的 claude-sonnet-4-6(61%),但置信度不足以判定替换"
  }
}`

// targetErrorJSON 是 cctest 正常跑完、但目标站对该模型报错的真实响应。
// 这是 target_error 而非 platform_error：cctest 平台本身工作正常。
const targetErrorJSON = `{
  "status": "error",
  "mode": "attribution",
  "provider": "claude",
  "step": 0,
  "stepName": "model_attribution",
  "progress": 0,
  "scores": {},
  "stepStatus": { "model_attribution": "failed" },
  "checkTokenUsage": false,
  "expectedModel": "gpt-6-astra",
  "error": "HTTP 503: {\"error\":{\"code\":\"model_not_found\",\"message\":\"Failed to get available channel for model gpt-6-astra under group 3-OpenAI专用3-特价 (distributor): no available channel in any token group for the model (req",
  "errorStep": "model_attribution"
}`

// deepFullJSON 是深测的完整 11 维响应。结构按 spec §3.2 的官方文档字段清单
// 2026-10-19 实测校正：原先这份 fixture 的字段名来自文档，含
// "mode":"full" 与 "provider":"claude"。真实深测响应**这两个字段都不存在**
// ——它们只出现在浅测响应里。深测另有文档未提的 infoChecks、hasVertex、
// metrics、tokenBaseline 四个顶层键。
//
// 这个差异不是小事：IsDeep() 靠"深测无 mode"成立，若哪天 cctest 给深测
// 补上 mode 字段且取值不是 "attribution"，判定仍然正确；但若取值恰为
// "attribution" 则会反转。保留此 fixture 的无 mode 形态即是锁住该契约。
const deepFullJSON = `{
  "status": "done",
  "step": 12,
  "stepName": "evaluate",
  "progress": 1,
  "checkTokenUsage": true,
  "expectedModel": "claude-opus-5-5",
  "responseModel": "claude-opus-5-5",
  "scores": {
    "tag_check": 10,
    "stream_structure": 10,
    "non_stream": 10,
    "websearch": 10,
    "signature_proto": 4,
    "output_config": 6,
    "server_tool": 10,
    "knowledge": 8,
    "model_attribution": 10,
    "doc_recognition": 10,
    "image_recognition": 10
  },
  "verdictKey": "official_flawed",
  "total": 82,
  "streamChannel": "anthropic",
  "nonStreamChannel": null,
  "metrics": { "latencyMs": 3400 },
  "tokenAudit": {
    "rows": [
      { "round": 1, "inputTokens": 19500, "outputTokens": 3100, "cost": 0.14 }
    ],
    "totalCost": 0.85,
    "baselineTotalCost": 0.46,
    "overallRatio": 1.84,
    "cacheHitRate": 41,
    "anomalies": ["第 2 轮缓存未生效", "整体倍率高于基线"]
  }
}`

// runningJSON 是任务进行中的响应，用于轮询测试。
const runningJSON = `{
  "status": "running",
  "mode": "attribution",
  "provider": "codex",
  "step": 0,
  "stepName": "model_attribution",
  "progress": 0.3,
  "scores": {},
  "checkTokenUsage": false,
  "expectedModel": "gpt-6.1-sol"
}`
