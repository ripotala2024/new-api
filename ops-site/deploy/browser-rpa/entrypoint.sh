#!/bin/sh
# RPA 浏览器容器入口：准备运行目录后交给 supervisor 管进程。
set -e

mkdir -p /var/log/supervisor /run "${CHROME_USER_DATA_DIR}"

# 清理上次异常退出残留的单例锁，否则 chromium 复用 profile 会拒绝启动。
rm -f "${CHROME_USER_DATA_DIR}/SingletonLock" \
      "${CHROME_USER_DATA_DIR}/SingletonCookie" \
      "${CHROME_USER_DATA_DIR}/SingletonSocket" 2>/dev/null || true

exec supervisord -c /etc/supervisor/conf.d/browser-rpa.conf
