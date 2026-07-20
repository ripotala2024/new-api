# RPA 有头浏览器容器

给 ops-site 查「无 API、只能页面查余额」这类站点用。核心思路：**密码只由人工在浏览器里输入，登录态持久化在容器里，ops-site / agent-browser 通过 CDP 复用已登录会话抓余额，全程不接触凭据。**

## 组成

| 组件 | 作用 |
|------|------|
| Xvfb | 虚拟显示，让 Chromium 以「有头」方式跑在无显示器的容器里 |
| Chromium | 有头浏览器，开 CDP（`--remote-debugging-port`）+ 持久化 `--user-data-dir` |
| x11vnc | 把 Xvfb 画面导出为 VNC |
| noVNC | 把 VNC 转成网页，人工登录入口 |
| socat | 把 Chromium 只绑 127.0.0.1 的 CDP 端口转发出来（Chromium 拒绝直接对外绑 CDP） |
| supervisor | 进程编排 + 崩溃自拉起 |

## 端口

| 端口 | 用途 | 本地绑定 |
|------|------|---------|
| 9222 | CDP，供 agent-browser / ops-site 连接抓余额 | `127.0.0.1:9222` |
| 6080 | noVNC，人工登录入口 | `127.0.0.1:6080` |

（容器内部另有 9333 = Chromium 真实 CDP、5900 = VNC，均不对外。）

## 快速开始

```bash
cd ops-site/deploy/browser-rpa
docker compose up -d --build
```

1. 浏览器打开 <http://127.0.0.1:6080/vnc.html>，点 Connect，进入容器里的 Chromium 桌面。
2. 在这个 Chromium 里手工打开目标站点、输账号密码登录。登录态写入 named volume（`rpa-profile-station-a`），容器重启不丢。
3. 验证 ops-site 侧能复用会话（宿主机执行）：

```bash
agent-browser connect 9222
agent-browser open https://目标站点/余额页
agent-browser eval "document.querySelector('余额选择器').innerText"
```

## 一站一 profile：新增站点

每个站点 = 一个 service + 独立 volume + 独立端口，登录态互不干扰。
在 `docker-compose.yml` 复制 `browser-station-a` 块，改：

- `container_name` / service 名
- `volumes` 指向新 named volume
- `ports` 换一对未占用端口（如 `9223:9222`、`6081:6080`）

底部 `volumes:` 声明对应新卷。已在文件里留了 `station-b` 注释模板。

## 会话过期处理

站点 cookie 会过期。ops-site 侧应做：查询前探活（是否被踢回登录页）+ 定时巡检；过期时钉钉 webhook 告警，人工重新打开 noVNC 登录一次即可。

## 常用运维

```bash
docker compose logs -f browser-station-a     # 看日志
docker compose restart browser-station-a     # 重启（登录态保留）
docker compose down                           # 停（保留 volume）
docker compose down -v                        # 停 + 清登录态（慎用）
curl -s http://127.0.0.1:9222/json/version    # 探 CDP 是否活
```

日志里的 `dbus`/`gcm registration` 报错是无头 Linux Chromium 的常规噪音，不影响功能。

## 公网加固（发布前必做）

当前是本地开发版，所有端口绑 `127.0.0.1`，靠回环隔离。上公网前：

1. **CDP 9222 不映射到宿主**：删掉 compose 里 `127.0.0.1:9222:9222`，让 ops-site 容器与本栈共用 `rpa-net` 内网，直接以 `rpa-browser-station-a:9222` 访问。CDP 无鉴权，谁连上谁能操控所有已登录站点，绝不能出内网。
2. **noVNC 走反代 + 权限校验**：参照 `../nginx.local.conf` 模式，noVNC 入口套 ops-site 鉴权，只有有权限的运维能打开登录页。
3. **给 x11vnc 加密码**：把 supervisord.conf 里 `-nopw` 换成 `-rfbauth <passwd文件>`。
