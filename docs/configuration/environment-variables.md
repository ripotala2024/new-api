# 系统环境变量配置

本文档列出 new-api 项目所有可配置的系统环境变量。

## 后端环境变量

后端环境变量在运行时生效，通过 `.env` 文件或系统环境变量设置。

### 数据库配置

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `SQL_DSN` | 数据库连接字符串 | - | `postgres://user:pass@localhost/dbname` |
| `REDIS_CONN_STRING` | Redis 连接字符串 | - | `redis://localhost:6379` |

### 服务配置

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `PORT` | HTTP 服务端口 | `3000` | `8080` |
| `SESSION_SECRET` | 会话密钥 | 随机生成 | `your-secret-key` |

### JWT 配置

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `JWT_SECRET` | JWT 签名密钥 | - | `your-jwt-secret` |
| `JWT_EXPIRES_IN` | JWT 过期时间 | `7d` | `24h` |

### 日志配置

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `LOG_LEVEL` | 日志级别 | `info` | `debug`, `warn`, `error` |

### 第三方服务

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `GITHUB_CLIENT_ID` | GitHub OAuth Client ID | - | `your-client-id` |
| `GITHUB_CLIENT_SECRET` | GitHub OAuth Client Secret | - | `your-client-secret` |

## 前端环境变量

前端环境变量在**构建时**生效，必须以 `VITE_` 开头。

### 应用配置

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `VITE_APP_TITLE` | 浏览器标签页标题 | `TokenAPI` | `灵妙 API` |
| `VITE_REACT_APP_VERSION` | 应用版本号 | 从 `package.json` 读取 | `1.0.0` |

### API 配置

| 变量名 | 说明 | 默认值 | 示例 |
|--------|------|--------|------|
| `VITE_API_BASE_URL` | 后端 API 基础路径 | `/api` | `https://api.example.com` |

## 使用方式

### 方式一：`.env` 文件

在项目根目录创建 `.env` 文件：

```bash
# 后端配置
SQL_DSN=postgres://user:pass@localhost:5432/newapi
REDIS_CONN_STRING=redis://localhost:6379
PORT=3000
SESSION_SECRET=your-secret-key
JWT_SECRET=your-jwt-secret

# 前端配置（构建时生效）
VITE_APP_TITLE=灵妙 API
VITE_API_BASE_URL=/api
```

### 方式二：命令行传参

```bash
# 后端运行时
PORT=8080 SQL_DSN=postgres://... ./new-api

# 前端构建时
VITE_APP_TITLE="灵妙 API" npm run build
```

### 方式三：Docker 环境变量

```yaml
# docker-compose.yml
services:
  new-api:
    image: new-api:latest
    environment:
      - PORT=3000
      - SQL_DSN=postgres://db:5432/newapi
      - VITE_APP_TITLE=灵妙 API  # 仅在构建镜像时有效
```

⚠️ **注意**：前端环境变量（`VITE_*`）仅在构建时生效，运行时修改无效。如需修改前端配置，必须重新构建。

## 配置优先级

1. 命令行传参（最高优先级）
2. `.env` 文件
3. 系统环境变量
4. 默认值（最低优先级）

## 安全建议

❌ **不要将敏感信息提交到版本控制**：
- `JWT_SECRET`
- `SESSION_SECRET`
- OAuth Client Secret
- 数据库密码

✅ **使用 `.env.example` 作为模板**：
```bash
# .env.example（提交到 git）
SQL_DSN=postgres://user:password@localhost:5432/dbname
JWT_SECRET=your-secret-here

# .env（添加到 .gitignore）
SQL_DSN=postgres://realuser:realpass@prod-db:5432/prod
JWT_SECRET=actual-production-secret
```

## 相关文档

- [HTML Title 配置](./html-title.md)
- [数据库配置](./database.md)
- [OAuth 配置](./oauth.md)
