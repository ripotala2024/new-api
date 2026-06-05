# 渠道模型测试（Story 5.1）

独立于主站的渠道审计工具。运营人员可以从 ops-site 后台快速跑一组身份/智力/输出控制三步测试，并把结果归档供后续审计回溯。

## 流程

1. 创建会话：填入 `provider_type` / `base_url` / `api_key` / `model` / `label`；明文 key 经 AES-256-GCM 加密后落库，密文绝不再回传
2. Step 1 身份认知：发送默认题库的 prompt，运营人工判读 pass/fail/skip + judge_note
3. Step 2 智力测试：题库按 category 分组（reasoning / coding / creative / general），同样人工判读
4. Step 3 输出控制：调 `cctest.ai` 申请临时密钥（5 分钟有效），通过 iframe 加载或复制参数手动验证
5. 综合结论：`final_mode=auto` 自动汇总三步，`final_mode=manual` 由运营覆盖；finalize 后会话不可再改

## API

前缀 `/api/v1/modeltest`，全部需要 admin 权限（`AdminAuth` 中间件兜底）。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/sessions` | 创建会话 |
| GET | `/sessions` | 列表（分页 + 过滤） |
| GET | `/sessions/:id` | 详情（含三步明细 + 题库快照） |
| POST | `/sessions/:id/clone` | 克隆会话参数 |
| POST | `/sessions/:id/api-key` | 返回明文 key（专用端点，独立审计） |
| POST | `/sessions/:id/steps/:no` | 保存某一步结果 |
| POST | `/sessions/:id/run-llm/:no` | 触发 LLM 单次调用 |
| POST | `/sessions/:id/cctest` | 申请 cctest 临时密钥 |
| POST | `/sessions/:id/finalize` | 提交综合结论 |
| GET | `/questions` | 取当前题库 |
| PUT | `/questions` | 更新题库（schema 校验） |

明文 API Key 仅 `/api-key` 端点返回；其他端点一律返回 `api_key_masked`。每次明文返回都会记 `modeltest.api_key_revealed` 审计。

## 配置

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `OPS_SITE_MODELTEST_TIMEOUT_MS` | 30000 | 单次 LLM 调用超时（毫秒） |
| `OPS_SITE_MODELTEST_CONCURRENCY` | 2 | 单 session 并发 LLM 调用上限 |
| `OPS_SITE_SECRET_KEY` | 必填 | 32 字节 base64，AES-256-GCM 加密 api_key 用 |

## 前端入口

- `/modeltest` 主测试页（创建会话 + 执行三步 + 综合结论）
- `/modeltest/history` 历史列表（分页 / provider+result+keyword 过滤 / 克隆）
- `/modeltest/sessions/$sessionId` 详情页（明细 + 克隆 + 查看明文 key）
- `/modeltest/questions` 题库编辑（admin only，三组增删改 + 校验 + 还原）

## 已知限制

- cctest.ai iframe 当前不支持外部传参，需要运营手动把临时 key 粘贴到对方页面
- 题库一次性加载到内存编辑；很大题库时没有分页（一般规模够用）
- 单 session 并发上限 2 是经验值，可按实际渠道速率上调

## 相关文档

- 设计：`docs/superpowers/specs/2026-06-04-story-5.1-model-test-design.md`
- 实施计划：`docs/superpowers/plans/2026-06-04-story-5.1-model-test-plan.md`
