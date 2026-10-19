package scheduler

// fixture 来自 2026-10-19 对 cctest.ai 的真实调用。

const runningFixture = `{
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

const shallowAttrMatchFixture = `{
  "status": "done",
  "mode": "attribution",
  "provider": "codex",
  "step": 1,
  "stepName": "evaluate",
  "progress": 1,
  "scores": { "model_attribution": 10 },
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
    "top": [{ "model": "gpt-6.1-sol", "probability": 77 }],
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
