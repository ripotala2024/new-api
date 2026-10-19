package store

// fixture 与 internal/cctest 包的测试数据同源（2026-10-19 真实调用抓取），
// 在此重复一份而不跨包复用：测试数据跨包共享会让两边的改动互相牵连，
// 而这些 JSON 正是两个包各自的输入契约。

const shallowAttrMatchFixture = `{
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
      { "model": "gpt-6-astra", "probability": 23 }
    ],
    "reason": "指纹归因为 gpt-6.1-sol(77%),与声称一致"
  }
}`

const targetErrorFixture = `{
  "status": "error",
  "mode": "attribution",
  "provider": "claude",
  "step": 0,
  "stepName": "model_attribution",
  "progress": 0,
  "scores": {},
  "checkTokenUsage": false,
  "expectedModel": "gpt-6-astra",
  "error": "HTTP 503: {\"error\":{\"code\":\"model_not_found\",\"message\":\"Failed to get available channel for model gpt-6-astra\"}}",
  "errorStep": "model_attribution"
}`

const deepFullFixture = `{
  "status": "done",
  "mode": "full",
  "provider": "claude",
  "step": 10,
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
    "anomalies": ["第 2 轮缓存未生效"]
  }
}`
