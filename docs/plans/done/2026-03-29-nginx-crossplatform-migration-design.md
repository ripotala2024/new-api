# Nginx 反代 + 跨平台迁移脚本设计

> 日期: 2026-03-29
> 目标: 本机 macOS 完整模拟 Docker Compose → K3S 迁移流程，脚本同时兼容 CentOS

## 1. 背景

- 生产环境: CentOS + 宿主机 nginx + Docker Compose (new-api + PG + Redis)
- 迁移目标: K3S 接管应用层，PG/Redis 留在 Docker Compose
- 本次目标: 在 macOS 上跑通 `migrate-to-k3s.sh` 全部 6 个 Phase，脚本改造后 CentOS 也能用

## 2. 域名与证书

| 环境 | 域名 | 证书文件 |
|------|------|----------|
| 测试 | api.api-dev.lingmiaoai.com | ssl/api-dev.lingmiaoai.crt/key |
| 生产 | api.lingmiaoai.com | ssl/lingmiaoai.crt/key |
| 备用 | zyapi.xmsxb.com | ssl/xmsxb.com.crt/key |

本机通过 /etc/hosts 将三个域名解析到 127.0.0.1。

## 3. 文件变更

### 3.1 docker-compose.yml — 恢复 new-api 服务

从 commit `49640bb0` 恢复 new-api 服务定义，保留当前 PG/Redis 的端口暴露（5432/6379）。
不恢复 docs 服务（与迁移无关）。

### 3.2 deploy/nginx/new-api.conf — 三域名 nginx 配置

结构:

```nginx
# 灰度 upstream，迁移时切换权重
upstream new-api-backend {
    server 127.0.0.1:3000;           # Docker Compose
    # server 127.0.0.1:30000 backup; # K3S NodePort（灰度时启用）
}

# === 测试: api.api-dev.lingmiaoai.com ===
server {
    listen 80;
    server_name api.api-dev.lingmiaoai.com;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl;
    http2 on;
    server_name api.api-dev.lingmiaoai.com;
    ssl_certificate     NGINX_SSL_DIR/api-dev.lingmiaoai.crt;
    ssl_certificate_key NGINX_SSL_DIR/api-dev.lingmiaoai.key;
    # ... 公共 location 配置
}

# === 生产: api.lingmiaoai.com ===
# 同上结构，换域名和证书路径

# === 备用: zyapi.xmsxb.com ===
# 同上结构，换域名和证书路径
```

公共 location 配置:
- proxy_pass http://new-api-backend
- SSE/streaming: proxy_buffering off, proxy_cache off, http/1.1, Connection ""
- 超时: proxy_read_timeout 300s, proxy_send_timeout 300s
- client_max_body_size 100m
- 标准 proxy headers (Host, X-Real-IP, X-Forwarded-For, X-Forwarded-Proto)

### 3.3 deploy/nginx/install-nginx.sh — 跨平台安装脚本

功能:
1. 检测平台 (macOS / Linux)
2. 确定 nginx 路径:
   - macOS: `/opt/homebrew/etc/nginx/`
   - Linux: `/etc/nginx/`
3. 复制 SSL 证书到 `$NGINX_SSL_DIR/`
4. 渲染 new-api.conf（替换 `NGINX_SSL_DIR` 占位符）并复制到 `$NGINX_CONF_DIR/`
5. 添加 /etc/hosts 解析（幂等，已存在则跳过）
6. `nginx -t` 测试 + reload

### 3.4 scripts/migrate-to-k3s.sh — 跨平台改造

#### 新增平台检测（脚本顶部）

```bash
detect_platform() {
    case "$(uname -s)" in
        Darwin) PLATFORM=macos ;;
        Linux)  PLATFORM=linux ;;
        *)      error "不支持的平台" ;;
    esac
}
```

#### 平台适配 helper 函数

| 函数 | macOS | Linux |
|------|-------|-------|
| `get_host_ip` | ifconfig grep | ip -4 addr show |
| `check_port PORT` | lsof -iTCP:PORT | ss -tlnp grep :PORT |
| `sed_inplace ARGS` | sed -i '' | sed -i |
| `nginx_reload` | sudo nginx -s reload | systemctl reload nginx |
| `nginx_conf_dir` | /opt/homebrew/etc/nginx | /etc/nginx |

#### 各 Phase 改动点

- Phase 1: `ss` → `check_port`
- Phase 2: `sed -i` → `sed_inplace`
- Phase 3: `ss` → `check_port`（验证 NodePort）
- Phase 4: nginx 路径 + reload 用 helper
- Phase 5: 无平台差异
- Phase 6: `curl` 验证无差异

## 4. 迁移流程（本机演练）

```
前置准备:
  1. docker compose up -d          # 启动 PG + Redis + new-api
  2. bash deploy/nginx/install-nginx.sh  # 安装 nginx 配置
  3. sudo nginx                    # 启动 nginx
  4. 验证: curl https://api.api-dev.lingmiaoai.com/api/status

迁移执行:
  bash scripts/migrate-to-k3s.sh
  → Phase 1: 暴露数据层端口（已暴露，验证即可）
  → Phase 2: 部署 K3S 应用层（kubectl apply -k deploy/k3d/）
  → Phase 3: 验证 NodePort 30000
  → Phase 4: Nginx 灰度切换（upstream 切到 30000）
  → Phase 5: 停止旧 new-api（docker compose stop new-api）
  → Phase 6: 全面验证
```

## 5. 不做的事

- 不新建 macOS 专用脚本，一套脚本跨平台
- 不改 k3d 集群配置（已就绪）
- 不恢复 docs 服务
- 不修改 K3S manifests
