#!/usr/bin/env bash
# 自包含测试：验证缺失依赖时 require_cmd 能自动安装、require_runtime 不自动安装。
# 用伪造的包管理器(假 yum/假 sudo)模拟，不触碰真实系统。
set -eu
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=_lib.sh
. "$SCRIPT_DIR/_lib.sh"

fail=0
check() { # desc expected actual
  if [ "$2" = "$3" ]; then printf 'PASS  %s\n' "$1"
  else printf 'FAIL  %s\n    期望: %s\n    实际: %s\n' "$1" "$2" "$3"; fail=1; fi
}

work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
fakebin="$work/bin"; mkdir -p "$fakebin"

# 假 sudo：剥掉 sudo 前缀直接执行后续命令。
cat > "$fakebin/sudo" <<EOF
#!/usr/bin/env bash
exec "\$@"
EOF
# 假 yum：仅认 "install -y <pkg>"，把同名可执行 stub 放进 fakebin，模拟“装好了”。
cat > "$fakebin/yum" <<EOF
#!/usr/bin/env bash
if [ "\$1" = "install" ] && [ "\$2" = "-y" ]; then
  pkg="\$3"
  printf '#!/usr/bin/env bash\necho stub-%s\n' "\$pkg" > "$fakebin/\$pkg"
  chmod +x "$fakebin/\$pkg"
  echo "FAKE-YUM-INSTALLED \$pkg" >> "$work/yum.log"
  exit 0
fi
echo "FAKE-YUM-OTHER \$*" >> "$work/yum.log"
exit 0
EOF
chmod +x "$fakebin/sudo" "$fakebin/yum"

# ---- Test 1: 已存在的命令直接短路，不触发安装 ----
( PATH="$fakebin:$PATH" MIGRATE_PM=yum require_cmd sh ) >/dev/null 2>&1
check "已存在命令返回0且不安装" "yes" "$([ ! -f "$work/yum.log" ] && echo yes || echo no)"

# ---- Test 2: 缺失工具命令 -> 自动安装 -> 复检通过 ----
miss="migblahxyz"   # 保证全平台都不存在
rm -f "$work/yum.log"
if ( PATH="$fakebin:$PATH" MIGRATE_PM=yum require_cmd "$miss" ) >/dev/null 2>&1; then rc2=0; else rc2=1; fi
check "缺失工具自动安装后返回0" "0" "$rc2"
check "确实调用了安装" "FAKE-YUM-INSTALLED $miss" "$(cat "$work/yum.log" 2>/dev/null || echo MISSING)"

# ---- Test 3: MIGRATE_NO_AUTOINSTALL=1 时不安装，退出非0 ----
# 用全新的缺失名，避免 Test 2 的 stub 残留在 fakebin 里。
miss3="mignoinstxyz"
rm -f "$work/yum.log"
if ( PATH="$fakebin:$PATH" MIGRATE_PM=yum MIGRATE_NO_AUTOINSTALL=1 require_cmd "$miss3" ) >/dev/null 2>&1; then rc3=0; else rc3=1; fi
check "禁用自动安装时退出非0" "1" "$rc3"
check "禁用时未触发安装" "yes" "$([ ! -f "$work/yum.log" ] && echo yes || echo no)"

# ---- Test 4: require_runtime 缺失运行时不自动安装(只提示并退出) ----
rm -f "$work/yum.log"
miss_rt="migdockerxyz"
if ( PATH="$fakebin:$PATH" MIGRATE_PM=yum MIGRATE_RUNTIME=docker \
     MIGRATE_KUBECTL=kubectl
     # 用 kubectl 模式指向一个不存在的 cli，确保 rt_cli 命中缺失
     MIGRATE_RUNTIME=kubectl MIGRATE_KUBECTL="$miss_rt" require_runtime ) >/dev/null 2>&1; then rc4=0; else rc4=1; fi
check "缺失运行时退出非0" "1" "$rc4"
check "运行时缺失绝不自动安装" "yes" "$([ ! -f "$work/yum.log" ] && echo yes || echo no)"

# ---- Test 5: 包名映射 awk -> gawk ----
check "awk 映射到 gawk" "gawk" "$(_pkg_for awk yum)"
check "jq 映射到自身" "jq" "$(_pkg_for jq yum)"

[ "$fail" -eq 0 ] && { echo "全部通过"; exit 0; } || { echo "有失败"; exit 1; }
