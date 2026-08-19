# HTML 标题配置

## 概述

前端应用的 HTML `<title>` 标签支持通过环境变量自定义，避免首屏加载时短暂显示默认标题。

## 配置方法

### 环境变量

- **变量名**: `VITE_APP_TITLE`
- **类型**: 字符串（可选）
- **默认值**: `"TokenAPI"`

### 设置方式

**开发环境** — 在项目根目录创建 `.env.local` 文件：

```bash
VITE_APP_TITLE="灵妙 AI"
```

**生产部署** — 在构建时注入环境变量：

```bash
VITE_APP_TITLE="My Custom API" npm run build
```

或在 Docker Compose / Kubernetes 配置中设置：

```yaml
environment:
  - VITE_APP_TITLE=灵妙 AI
```

## 注意事项

- 此配置仅影响构建时生成的静态 HTML 文件
- 应用运行后，JavaScript 可能会从后端获取站名并动态更新标题
- 两套前端主题（default / classic）均已支持此配置
