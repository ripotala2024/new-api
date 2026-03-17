# Project Context: new-api

## Description

AI API 网关/代理服务，聚合 40+ 上游 AI 提供商（OpenAI、Claude、Gemini、Azure、AWS Bedrock 等）于统一 API 之后，提供用户管理、计费、限流和管理后台。

## Tech Stack

- **Backend**: Go 1.22+ / Gin / GORM v2
- **Frontend**: React 18 / Vite / Semi Design UI (@douyinfe/semi-ui)
- **Databases**: SQLite, MySQL, PostgreSQL（三库同时兼容）
- **Cache**: Redis (go-redis) + in-memory
- **Auth**: JWT, WebAuthn/Passkeys, OAuth (GitHub, Discord, OIDC)
- **Frontend PM**: Bun
- **i18n**: go-i18n (backend), i18next (frontend, zh/en/fr/ru/ja/vi)

## Architecture

分层架构: Router → Controller → Service → Model

| Directory | Purpose |
|-----------|---------|
| `router/` | HTTP 路由 |
| `controller/` | 请求处理 |
| `service/` | 业务逻辑 |
| `model/` | 数据模型 (GORM) |
| `relay/` | AI API 中继/代理 |
| `relay/channel/` | 各提供商适配器 |
| `middleware/` | 认证、限流、CORS、日志 |
| `setting/` | 配置管理 |
| `common/` | 共享工具 |
| `dto/` | 数据传输对象 |
| `constant/` | 常量定义 |
| `types/` | 类型定义 |
| `i18n/` | 后端国际化 |
| `oauth/` | OAuth 实现 |
| `web/` | React 前端 |

## Key Constraints

1. **JSON**: 所有 JSON 操作必须使用 `common/json.go` 封装函数，禁止直接 import `encoding/json`
2. **数据库兼容**: 所有 DB 代码必须同时兼容 SQLite、MySQL、PostgreSQL
3. **前端包管理**: 使用 Bun
4. **新渠道**: 实现新 channel 时需确认 StreamOptions 支持
5. **DTO 零值**: 上游中继请求 DTO 的可选标量字段必须使用指针类型 + `omitempty`
6. **受保护信息**: 项目名称和组织标识不可修改或删除
