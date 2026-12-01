# 分析站风格前端重构：浏览器验收脚本

对应 Feature Spec：`docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-design.md`。

脚本不依赖 `ops-site/web` 的依赖树。`playwright-core`、`pngjs` 与 `pixelmatch` 放在任意目录，用 `OPS_BROWSER_MODULE_DIR` 指过去；浏览器用本机 Chrome。

```bash
mkdir -p /tmp/ops-ui-tools && (cd /tmp/ops-ui-tools && npm init -y >/dev/null && npm i playwright-core@1 pngjs@7 pixelmatch@5)

export OPS_BROWSER_MODULE_DIR=/tmp/ops-ui-tools
export CHROME_BIN="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
export OPS_BASE_URL=http://127.0.0.1:3012          # 被测实例
export OPS_ENV_FILE=/path/to/that/instance/.env    # 只读取 OPS_ADMIN_USER / OPS_ADMIN_PASSWORD
export OPS_UI_ARTIFACT_DIR=/tmp/ops-ui-artifacts

node qa/analytics-ui/shell.mjs                     # 外层框架：AC-1/2/3/9/10/15
OPS_BASELINE_URL=http://127.0.0.1:3013 \
  node qa/analytics-ui/legacy-visual.mjs           # AC-11：旧页面与改动前实例逐像素对比
node qa/analytics-ui/deeplinks.mjs                 # AC-5：未登录打开旧地址/钉钉链接 → 登录 → 落到原生页面
node qa/analytics-ui/userbalance.mjs               # 用户余额监控
node qa/analytics-ui/latmon.mjs                    # 延迟预警（含 ?event= 深链）
node qa/analytics-ui/errmon.mjs                    # 报错监控列表、事件详情、日志抽屉
node qa/analytics-ui/dashboard.mjs                 # 渠道健康
node qa/analytics-ui/channel-balance.mjs           # 渠道余额监控
```

页面脚本用 `page.route` 拦截各功能的 `/f/<id>/api/**`，返回 `fixtures*.mjs` 中的模拟数据；写请求只在浏览器内应答，不会发到后端。
`channel-balance.mjs` 最后一项冒烟检查会读取被测实例的真实上游目标列表（只读）。

开发联调可用 Vite：`OPS_DEV_BACKEND=http://127.0.0.1:3012 OPS_DEV_PORT=5181 npx vite --host 127.0.0.1`（在 `web/` 下），
再把 `OPS_BASE_URL` 指向 `http://127.0.0.1:5181`；登录、接口与旧页面由 dev server 代理到后端实例。

被测实例请使用数据目录副本启动（`serve --env <副本>/.env`，工作目录为副本目录），不要直接用日常开发的 `data/`。`legacy-visual.mjs` 需要另起一个改动前构建的实例作为基线，两个实例使用同一份数据副本。
