---
bugRef: BUG-ANALYTICS-ENVIRONMENT-VERSION-DISPLAY
contractVersion: dev-debug/v2
statusAuthority: Plane / Agent-OS
category: browser
severity: low
sourceCommit: 2e60906d0ceb17c00fce6f878b46972ceb2c485a
createdAt: 2026-11-30T06:06:03.449Z
status: BLOCKED
---

# 分析站环境名称与版本号首屏显示

1. **现象与环境**：用户截图标题显示「镜像测试版」，首屏未看到版本。现场镜像及接口值未核对，不访问生产。
2. **复现**：在相同固定状态下，独立构建原始提交，浏览器观察到顶部文案错误且版本超出首屏。见 [证据索引](diagnosis-evidence.md)。
3. **最小场景**：打开经营总览，服务返回镜像模式、正式环境名和非空版本；无需 PG、Redis、OSS 或生产会话。
4. **假设**：优先核对前端名称与版本摆放，其次核对构建版本注入，再核对现场镜像及环境名。
5. **探针**：原始构建在 DOM 中有版本号，但标题写死且首屏不可见；本地后端版本字段测试和构建注入测试通过。
6. **根因**：页面标题及部分外壳文案写死了测试环境；版本号只在侧栏底部和页脚，容易超出首屏。左侧老版默认文案另受环境显示名缺省影响，现场状态未核实。
7. **修复**：在本地页面标题旁显示实际环境名和版本，缺省使用中性模式名称；保留只读模式提示。不改部署、数据或权限。
8. **回归**：浏览器回放与前端构建 PASS；未提交，修复 SHA 和正式候选回归未绑定。
9. **剩余项**：核对现场 /status 的 environment.name 和 version，取得提交授权后再绑定修复提交与候选证据。

<!-- AIB_BUG_RECORD_START -->
```json
{
  "bugRef": "BUG-ANALYTICS-ENVIRONMENT-VERSION-DISPLAY",
  "contractVersion": "dev-debug/v2",
  "statusAuthority": "Plane / Agent-OS",
  "category": "browser",
  "severity": "low",
  "sourceCommit": "2e60906d0ceb17c00fce6f878b46972ceb2c485a",
  "createdAt": "2026-11-30T06:06:03.449Z",
  "status": "BLOCKED",
  "repositoryId": "ripotala2024/new-api",
  "formalRef": null,
  "diagnosisProfile": "standard",
  "profileReason": "同一截图有两个显示异常，需区分构建元数据、页面渲染和实际部署状态。",
  "failureOwnership": "pre-existing",
  "symptom": "页面标题显示「镜像测试版」，版本号未出现在首屏。",
  "environment": {
    "branch": "feat/ranking-duckdb-lab",
    "runtime": "Chrome 157.0.8103.79",
    "surface": "本机回环，状态接口为固定测试数据"
  },
  "minimalRepro": "用已编译 Portal 和固定 /status 响应（mirror、正式分析站、v0.1.2），以 1280×650 或 390×844 打开经营总览。前者标题显示测试版，版本仍在侧栏底部；后者侧栏默认隐藏。浏览器和回环服务运行后自动退出。",
  "hypotheses": [
    {
      "id": "H-01",
      "cause": "标题忽略环境名，版本号位于侧栏下方。",
      "prediction": "输入正确的环境名和版本号，标题仍写死为测试版、版本仍在首屏外。",
      "state": "confirmed"
    },
    {
      "id": "H-02",
      "cause": "当前源码的构建版本没有进入页面。",
      "prediction": "浏览器 DOM 中找不到传入的 v0.1.2。",
      "state": "refuted"
    },
    {
      "id": "H-03",
      "cause": "现场容器运行旧构建，或环境名没有传入。",
      "prediction": "现场状态接口缺少 version 或 environment.name。",
      "state": "inconclusive"
    }
  ],
  "probes": [
    {
      "id": "P-01",
      "hypothesisId": "H-01",
      "variable": "固定 /status 后观察页面标题和视口",
      "prediction": "名称被忽略且版本超出首屏。",
      "evidenceIds": [
        "EVID-ANALYTICS-IDENTITY-BASELINE"
      ],
      "conclusion": "confirmed"
    },
    {
      "id": "P-02",
      "hypothesisId": "H-02",
      "variable": "检查旧页面 DOM 的版本文本",
      "prediction": "旧页面未取得状态接口提供的版本。",
      "evidenceIds": [
        "EVID-ANALYTICS-IDENTITY-BASELINE"
      ],
      "conclusion": "refuted"
    }
  ],
  "rootCause": "页面标题及部分外壳文案写死了测试环境；版本号只在侧栏底部和页脚，容易超出首屏。左侧老版默认文案另受环境显示名缺省影响，现场状态未核实。",
  "fixCommit": null,
  "candidateSha": null,
  "originObservationRef": {
    "kind": "evidence",
    "evidenceId": "EVID-ANALYTICS-IDENTITY-BASELINE"
  },
  "confirmedHypothesisId": "H-01",
  "regressionPairs": [
    {
      "mode": "test",
      "definition": {
        "scenarioId": "analytics-portal-environment-and-version",
        "testRef": ".aib-runtime/evidence/debug-analytics-identity.ZRMPYW/browser.cjs",
        "commandOrUrl": "node .aib-runtime/evidence/debug-analytics-identity.ZRMPYW/browser.cjs .aib-runtime/evidence/debug-analytics-identity.ZRMPYW baseline",
        "testDigest": "8e4052c3ad2030955ce15a4c60641c09bf3fccd04330b0c134f0f86965568d20",
        "fixtureDigest": "b4b860255f111c7641729ff097079c39164e4a54d7a2c05a1c589c1c2885653b",
        "expectationDigest": "7c01e1d71dfb5f9e81b8850933cc3280ceae8c2b34fb6944fd3bce6827d68f36",
        "resetDigest": "94662aab86d2ffdc295393c4bea0973d54730b48587d5a9c2af6b07e5f44bb94"
      },
      "redEvidenceId": "EVID-ANALYTICS-IDENTITY-BASELINE",
      "greenEvidenceId": null
    }
  ],
  "repairAttempts": [],
  "attemptEvidence": [],
  "architectureReviews": [],
  "candidateEvidenceRefs": [],
  "resumeAction": "核对现场 /status 的 environment.name 和 version，取得提交授权后再绑定修复提交与候选证据。",
  "reproductionEvidence": [
    {
      "evidenceId": "EVID-ANALYTICS-IDENTITY-BASELINE",
      "kind": "browser",
      "commandOrUrl": "node .aib-runtime/evidence/debug-analytics-identity.ZRMPYW/browser.cjs .aib-runtime/evidence/debug-analytics-identity.ZRMPYW baseline",
      "status": "FAIL",
      "reason": "版本元数据存在，但环境名称未用于标题，桌面和窄屏的版本位置不是首屏。",
      "observation": "输入正式分析站和 v0.1.2 后，标题仍显示镜像测试版；旧侧栏 DOM 能读到 v0.1.2，但首屏不可见。",
      "exitCode": 1,
      "observedAt": "2026-11-30T06:03:26.235Z",
      "sourceRevision": "2e60906d0ceb17c00fce6f878b46972ceb2c485a",
      "artifacts": [
        ".aib-runtime/evidence/debug-analytics-identity.ZRMPYW/baseline.log",
        ".aib-runtime/evidence/debug-analytics-identity.ZRMPYW/baseline-production-desktop.png",
        ".aib-runtime/evidence/debug-analytics-identity.ZRMPYW/baseline-production-mobile.png"
      ],
      "debug": {
        "roles": [
          "original-failure",
          "minimal-repro",
          "red-regression",
          "probe"
        ],
        "scenarioId": "analytics-portal-environment-and-version",
        "definitionDigest": "f394804ba6692223c08722739c7c791dd3ea8abb4920d369ed19a76910a92c98",
        "failureFingerprint": "898acabb2d5b5c6c839dd9fcc60e2c71f69328645e82562604698cd5231910f0",
        "context": {
          "surface": "browser",
          "viewport": "1280×650；390×844",
          "runtime": "Chrome 157.0.8103.79",
          "interactionDigest": "8e4052c3ad2030955ce15a4c60641c09bf3fccd04330b0c134f0f86965568d20",
          "fixtureDigest": "b4b860255f111c7641729ff097079c39164e4a54d7a2c05a1c589c1c2885653b"
        }
      }
    }
  ],
  "regressionEvidence": [],
  "remainingRisk": [
    "现场接口和实际镜像未观察，不能断言线上版本。",
    "本地已修复并通过回放，未提交、未部署，正式候选证据未绑定。"
  ]
}
```
<!-- AIB_BUG_RECORD_END -->
