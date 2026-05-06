#!/bin/bash

set -e  # 遇到错误立即退出

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# 脚本所在目录
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

echo -e "${BLUE}========================================${NC}"
echo -e "${BLUE}  灵妙AI文档站点 - 静态构建脚本${NC}"
echo -e "${BLUE}========================================${NC}"
echo ""

# 1. 检查 bun 是否安装
echo -e "${YELLOW}[1/5]${NC} 检查 bun 环境..."
if ! command -v bun &> /dev/null; then
    echo -e "${RED}✗ 错误: 未找到 bun 命令${NC}"
    echo -e "${YELLOW}请先安装 bun: curl -fsSL https://bun.sh/install | bash${NC}"
    exit 1
fi
echo -e "${GREEN}✓ bun 版本: $(bun --version)${NC}"
echo ""

# 2. 检查依赖是否安装
echo -e "${YELLOW}[2/5]${NC} 检查项目依赖..."
if [ ! -d "node_modules" ]; then
    echo -e "${YELLOW}⚠ node_modules 不存在，正在安装依赖...${NC}"
    bun install --frozen-lockfile
    echo -e "${GREEN}✓ 依赖安装完成${NC}"
else
    echo -e "${GREEN}✓ 依赖已存在${NC}"
fi
echo ""

# 3. 清理旧的构建产物
echo -e "${YELLOW}[3/5]${NC} 清理旧的构建产物..."
if [ -d ".vitepress/dist" ]; then
    rm -rf .vitepress/dist
    echo -e "${GREEN}✓ 已清理旧的 dist 目录${NC}"
else
    echo -e "${GREEN}✓ 无需清理${NC}"
fi
echo ""

# 4. 执行构建
echo -e "${YELLOW}[4/5]${NC} 开始构建静态文件..."
echo -e "${BLUE}----------------------------------------${NC}"
bun run build
echo -e "${BLUE}----------------------------------------${NC}"
echo ""

# 5. 验证构建结果
echo -e "${YELLOW}[5/5]${NC} 验证构建结果..."
if [ ! -d ".vitepress/dist" ]; then
    echo -e "${RED}✗ 构建失败: dist 目录不存在${NC}"
    exit 1
fi

# 统计文件数量和大小
FILE_COUNT=$(find .vitepress/dist -type f | wc -l | tr -d ' ')
DIST_SIZE=$(du -sh .vitepress/dist | cut -f1)

echo -e "${GREEN}✓ 构建成功！${NC}"
echo ""
echo -e "${BLUE}========================================${NC}"
echo -e "${GREEN}构建完成统计:${NC}"
echo -e "  📁 输出目录: ${BLUE}.vitepress/dist${NC}"
echo -e "  📄 文件数量: ${BLUE}${FILE_COUNT}${NC}"
echo -e "  💾 总大小:   ${BLUE}${DIST_SIZE}${NC}"
echo -e "${BLUE}========================================${NC}"
echo ""

# 6. 提示后续操作
echo -e "${YELLOW}后续操作:${NC}"
echo -e "  ${GREEN}1.${NC} 本地预览: ${BLUE}bun run preview${NC}"
echo -e "  ${GREEN}2.${NC} 部署到 Nginx: ${BLUE}cp -r .vitepress/dist/* /usr/share/nginx/html/${NC}"
echo -e "  ${GREEN}3.${NC} 部署到 OSS: ${BLUE}ossutil cp -r .vitepress/dist/ oss://your-bucket/ --update${NC}"
echo ""
