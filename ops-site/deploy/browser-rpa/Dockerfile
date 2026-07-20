# RPA 有头浏览器容器（余额查询用）
#
# 组成：Xvfb（虚拟显示）+ Chromium（有头 + CDP）+ x11vnc（VNC 服务）
#       + noVNC/websockify（Web 登录入口）+ socat（CDP 端口转发）
#       + supervisor（进程管理）
#
# 用途：人工通过 noVNC 网页登录目标站点，登录态持久化在 user-data-dir；
#       ops-site / agent-browser 通过 CDP 复用已登录会话查余额，全程不接触密码。
FROM debian:bookworm-slim

# 国内构建可解开下面两行换清华源加速（公网 CI 保持默认）。
# RUN sed -i 's|deb.debian.org|mirrors.tuna.tsinghua.edu.cn|g' /etc/apt/sources.list.d/debian.sources

ENV DEBIAN_FRONTEND=noninteractive

RUN apt-get update && apt-get install -y --no-install-recommends \
        chromium \
        xvfb \
        x11vnc \
        novnc \
        websockify \
        socat \
        supervisor \
        fonts-noto-cjk \
        ca-certificates \
        dumb-init \
    && rm -rf /var/lib/apt/lists/*

# noVNC 默认页指向 vnc.html，软链成 index.html 免带 query 参数。
RUN ln -sf /usr/share/novnc/vnc.html /usr/share/novnc/index.html

# 持久化登录态目录（compose 挂 volume 到此）。
RUN mkdir -p /profile
ENV CHROME_USER_DATA_DIR=/profile

# 显示与端口（可被 compose 环境变量覆盖）。
ENV DISPLAY=:99 \
    SCREEN_GEOMETRY=1440x900x24 \
    CDP_PORT=9222 \
    CDP_INTERNAL_PORT=9333 \
    VNC_PORT=5900 \
    NOVNC_PORT=6080 \
    START_URL=about:blank

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
COPY supervisord.conf /etc/supervisor/conf.d/browser-rpa.conf
RUN chmod +x /usr/local/bin/entrypoint.sh

# CDP（socat 转发后）与 noVNC Web 口。VNC 5900 不对外，仅 noVNC 内部用。
EXPOSE 9222 6080

ENTRYPOINT ["/usr/bin/dumb-init", "--"]
CMD ["/usr/local/bin/entrypoint.sh"]
