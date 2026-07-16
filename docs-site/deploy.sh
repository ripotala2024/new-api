#!/bin/bash

set -euo pipefail

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# 脚本所在目录
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 站点 → COS bucket 映射（appid 1362340643，region ap-beijing，凭证由 coscli 预先配好）
# macOS 自带 bash 3.2 无关联数组，用 case 函数 + 站点列表兼容
ALL_SITES="lingmiao zyapi"

# bucket 未写入 coscli config 的 buckets 段，需显式指定 endpoint
COS_ENDPOINT="cos.ap-beijing.myqcloud.com"

bucket_of() {
  case "$1" in
    lingmiao) echo "lingmiao-docs-1362340643" ;;
    zyapi)    echo "zyapi-docs-1362340643" ;;
    *)        echo "" ;;
  esac
}

echo -e "${BLUE}========================================${NC}"
echo -e "${BLUE}  灵妙AI文档站点 - coscli 部署脚本${NC}"
echo -e "${BLUE}========================================${NC}"
echo ""

# 检查 coscli
if ! command -v coscli &> /dev/null; then
  echo -e "${RED}✗ 错误: 未找到 coscli 命令${NC}"
  exit 1
fi

# 解析目标站点：无参则全部，否则逐个校验
TARGETS=()
if [ "$#" -eq 0 ]; then
  TARGETS=($ALL_SITES)
else
  for site in "$@"; do
    if [ -z "$(bucket_of "$site")" ]; then
      echo -e "${RED}✗ 错误: 未知站点 '${site}'，可选: ${ALL_SITES}${NC}"
      exit 1
    fi
    TARGETS+=("$site")
  done
fi

echo -e "${GREEN}✓ 目标站点: ${TARGETS[*]}${NC}"
echo ""

# 逐站构建并上传
for site in "${TARGETS[@]}"; do
  bucket="$(bucket_of "$site")"
  echo -e "${BLUE}----------------------------------------${NC}"
  echo -e "${YELLOW}[${site}]${NC} 开始构建..."
  bun run build:sites "$site"

  dist="dist-sites/${site}"
  if [ ! -f "${dist}/index.html" ]; then
    echo -e "${RED}✗ 错误: ${dist}/index.html 不存在，构建可能失败${NC}"
    exit 1
  fi

  echo -e "${YELLOW}[${site}]${NC} 即将镜像同步到 cos://${bucket}/ （含删除多余文件）"
  coscli sync "${dist}/" "cos://${bucket}/" --delete -r -e "$COS_ENDPOINT"

  echo -e "${GREEN}✓ [${site}] 已部署 → cos://${bucket}/${NC}"
  echo ""
done

echo -e "${BLUE}========================================${NC}"
echo -e "${GREEN}全部完成: ${TARGETS[*]}${NC}"
echo -e "${BLUE}========================================${NC}"
