#!/bin/bash

set -e

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 前端主题: default 或 classic，通过参数或环境变量指定
THEME="${1:-${FRONTEND_THEME:-default}}"
if [ "$THEME" != "default" ] && [ "$THEME" != "classic" ]; then
    echo -e "${RED}✗ 无效主题: $THEME (可选: default, classic)${NC}"
    exit 1
fi

PIDS=()
DEV_PORTS=(3000 3001 5173)

# 杀死占用指定端口的进程
kill_port() {
    local port="$1"
    local pids
    pids=$(lsof -tiTCP:"$port" -sTCP:LISTEN 2>/dev/null || true)
    if [ -n "$pids" ]; then
        echo -e "${YELLOW}  端口 $port 被占用 (PID: $pids)，正在清理...${NC}"
        echo "$pids" | xargs kill -9 2>/dev/null || true
        sleep 1
    fi
}

# 清理函数：退出时杀掉所有子进程树
cleanup() {
    echo ""
    echo -e "${YELLOW}正在停止所有服务...${NC}"
    for pid in "${PIDS[@]}"; do
        if kill -0 "$pid" 2>/dev/null; then
            # 杀掉进程及其子进程
            pkill -P "$pid" 2>/dev/null
            kill "$pid" 2>/dev/null
        fi
    done
    wait 2>/dev/null
    echo -e "${GREEN}所有服务已停止${NC}"
    exit 0
}

trap cleanup SIGINT SIGTERM

echo -e "${BLUE}========================================${NC}"
echo -e "${BLUE}  New-API 开发模式快速启动${NC}"
echo -e "${BLUE}========================================${NC}"
echo ""

# 0. 释放开发端口
echo -e "${YELLOW}[0]${NC} 释放开发端口 (${DEV_PORTS[*]})..."
for port in "${DEV_PORTS[@]}"; do
    kill_port "$port"
done
echo -e "${GREEN}✓ 端口已就绪${NC}"
echo ""

# 1. 检查 Go 环境
echo -e "${YELLOW}[1/7]${NC} 检查 Go 环境..."
if ! command -v go &> /dev/null; then
    echo -e "${RED}✗ 错误: 未找到 go 命令${NC}"
    exit 1
fi
echo -e "${GREEN}✓ Go 版本: $(go version | awk '{print $3}')${NC}"
echo ""

# 2. 检查数据库连接
echo -e "${YELLOW}[2/7]${NC} 检查数据库连接..."

# 检查 PostgreSQL
if docker ps --filter "name=pg" --format "{{.Names}}" | grep -qE "(postgres|pg)"; then
    echo -e "${GREEN}✓ PostgreSQL 容器运行中${NC}"
else
    echo -e "${RED}✗ PostgreSQL 容器未运行${NC}"
    echo -e "${YELLOW}提示: 运行 'docker compose -f docker-compose.infra.yml up -d postgres' 启动${NC}"
    exit 1
fi

# 检查 Redis
if docker ps --filter "name=redis" --format "{{.Names}}" | grep -q "redis"; then
    echo -e "${GREEN}✓ Redis 容器运行中${NC}"
else
    echo -e "${RED}✗ Redis 容器未运行${NC}"
    echo -e "${YELLOW}提示: 运行 'docker compose -f docker-compose.infra.yml up -d redis' 启动${NC}"
    exit 1
fi
echo ""

# 3. 加载环境变量
echo -e "${YELLOW}[3/7]${NC} 加载环境变量..."
if [ -f ".env.local" ]; then
    export $(grep -v '^#' .env.local | xargs)
    echo -e "${GREEN}✓ 已加载 .env.local${NC}"
else
    echo -e "${YELLOW}⚠ .env.local 不存在，使用默认配置${NC}"
    export SQL_DSN="postgresql://root:123456@localhost:5432/new-api"
    export REDIS_CONN_STRING="redis://:@localhost:6379"
    export SESSION_SECRET="local-dev-secret"
    export TZ="Asia/Shanghai"
fi
echo ""

# 4. 准备前端占位文件（开发模式）
echo -e "${YELLOW}[4/7]${NC} 准备前端占位文件..."
mkdir -p web/default/dist web/classic/dist
if [ ! -f "web/default/dist/index.html" ]; then
    echo '<!doctype html><html><head><title>dev</title></head><body>use frontend dev server</body></html>' > web/default/dist/index.html
fi
if [ ! -f "web/classic/dist/index.html" ]; then
    echo '<!doctype html><html><head><title>dev</title></head><body>use frontend dev server</body></html>' > web/classic/dist/index.html
fi
echo -e "${GREEN}✓ 前端占位文件已就绪${NC}"
echo ""

# 5. 编译后端
echo -e "${YELLOW}[5/7]${NC} 编译后端..."
if [ ! -f "new-api" ] || [ "main.go" -nt "new-api" ]; then
    echo -e "${BLUE}正在编译...${NC}"
    go build -o new-api .
    echo -e "${GREEN}✓ 编译完成${NC}"
else
    echo -e "${GREEN}✓ 二进制文件已是最新${NC}"
fi
echo ""

# 6. 启动前端开发服务器
echo -e "${YELLOW}[6/7]${NC} 启动前端开发服务器..."
if ! command -v bun &> /dev/null; then
    echo -e "${RED}✗ 错误: 未找到 bun 命令${NC}"
    exit 1
fi
(cd "web/$THEME" && bun run dev) &
FRONTEND_PID=$!
PIDS+=($FRONTEND_PID)
sleep 3
if kill -0 "$FRONTEND_PID" 2>/dev/null; then
    echo -e "${GREEN}✓ 前端服务已启动 (PID: $FRONTEND_PID, 端口: 3001)${NC}"
else
    echo -e "${RED}✗ 前端服务启动失败${NC}"
    exit 1
fi
echo ""

# 7. 启动后端服务
echo -e "${YELLOW}[7/7]${NC} 启动后端服务..."
echo -e "${BLUE}----------------------------------------${NC}"
echo -e "${GREEN}环境配置:${NC}"
echo -e "  后端:   ${BLUE}http://localhost:3000${NC}"
echo -e "  前端:   ${BLUE}http://localhost:3001${NC}"
echo -e "  数据库: ${BLUE}${SQL_DSN}${NC}"
echo -e "  Redis:  ${BLUE}${REDIS_CONN_STRING}${NC}"
echo -e "${BLUE}----------------------------------------${NC}"
echo ""
echo -e "${GREEN}服务启动中...${NC}"
echo -e "${YELLOW}按 Ctrl+C 停止所有服务${NC}"
echo ""

# 启动后端
./new-api &
BACKEND_PID=$!
PIDS+=($BACKEND_PID)

# 等待所有子进程，Ctrl+C 触发 cleanup
set +e
wait
cleanup
