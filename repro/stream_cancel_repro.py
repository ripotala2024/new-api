#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
复现:流式请求中客户端提前断开时,网关是否 cancel 上游,决定了上游会不会
继续生成(继续计费)。

闭环三方(全在本机,零依赖、零成本):
  上游 mock  :SSE 慢速吐 token,记录"实际生成了多少个"。检测到连接被关闭即停止。
  迷你网关   :把上游 SSE 转发给客户端。两种模式:
                bug 模式(cancel_upstream=False)—— 复刻 new-api 现状:
                    上游请求用 background context(即 http.NewRequest),
                    客户端断开后网关只停止向下游写,却不关上游连接 → 上游吐满全程。
                fix 模式(cancel_upstream=True)—— 复刻建议改法:
                    用 c.Request.Context(),客户端断开立即关上游连接 → 上游尽早停。
  客户端     :收到前 N 个 token 就主动断开(模拟前端 abort / 短超时 / 关页面)。

对比两种模式下"上游实际生成的 token 数",直观看到被浪费(仍计费)的 output。
"""
import json
import socket
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# ---- 可调参数 ----
UPSTREAM_PORT = 8801
GATEWAY_PORT = 8811
TOTAL_TOKENS = 60        # 上游最多生成多少个 token(模拟一次较长回答)
GEN_INTERVAL = 0.05      # 每个 token 间隔秒(模拟推理速度)
CLIENT_RECV_TOKENS = 3   # 客户端收到几个 token 后就断开

# 上游生成结果:{mode: 实际生成的 token 数}
RESULTS = {}
RESULTS_LOCK = threading.Lock()


class UpstreamHandler(BaseHTTPRequestHandler):
    """上游 mock:慢速吐 SSE,连接被关就停止,并记录生成数。"""

    def log_message(self, *_):  # 静音默认日志
        pass

    def do_POST(self):
        mode = self.headers.get("X-Repro-Mode", "unknown")
        length = int(self.headers.get("Content-Length", 0) or 0)
        if length:
            self.rfile.read(length)  # 读掉 body,避免连接状态混乱

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        generated = 0
        for i in range(TOTAL_TOKENS):
            chunk = "data: %s\n\n" % json.dumps(
                {"choices": [{"delta": {"content": "tok%d " % i}}]}
            )
            try:
                self.wfile.write(chunk.encode())
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError, OSError):
                # 网关关闭了到上游的连接 → 上游侧写失败 → 停止生成
                break
            generated = i + 1
            time.sleep(GEN_INTERVAL)

        with RESULTS_LOCK:
            RESULTS[mode] = generated


class GatewayHandler(BaseHTTPRequestHandler):
    """迷你网关:转发上游 SSE 给客户端。cancel_upstream 决定断开时是否关上游。"""

    cancel_upstream = False  # 由 main 动态设置

    def log_message(self, *_):
        pass

    def do_POST(self):
        mode = "fix(cancel上游)" if self.cancel_upstream else "bug(不cancel上游)"
        length = int(self.headers.get("Content-Length", 0) or 0)
        if length:
            self.rfile.read(length)

        # 连上游(相当于 client.Do(req))
        up = socket.create_connection(("127.0.0.1", UPSTREAM_PORT))
        req = (
            "POST /v1/chat/completions HTTP/1.1\r\n"
            "Host: 127.0.0.1\r\n"
            "X-Repro-Mode: %s\r\n"
            "Content-Length: 0\r\n"
            "Connection: close\r\n\r\n" % mode
        )
        up.sendall(req.encode())
        up_file = up.makefile("rb")

        # 跳过上游响应头
        while True:
            line = up_file.readline()
            if line in (b"\r\n", b"", b"\n"):
                break

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        client_gone = False
        while True:
            line = up_file.readline()
            if not line:
                break  # 上游结束
            if client_gone:
                # 现状(bug):客户端早断了,网关仍在读上游并丢弃,不关上游连接。
                # 这正是 http.NewRequest 用 background context 的效果:上游照吐照计费。
                continue
            try:
                self.wfile.write(line)
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError, OSError):
                client_gone = True
                if self.cancel_upstream:
                    # 修复:等价于 http.NewRequestWithContext(c.Request.Context(), ...)
                    # 客户端断开 → 立即关上游连接 → 上游停止生成。
                    up.close()
                    return
        up.close()


def run_server(server):
    server.serve_forever()


def simulate_client(gateway_port):
    """连网关,收到 CLIENT_RECV_TOKENS 个 token 后主动断开。"""
    s = socket.create_connection(("127.0.0.1", gateway_port))
    s.sendall(
        (
            "POST /v1/chat/completions HTTP/1.1\r\n"
            "Host: 127.0.0.1\r\n"
            "Content-Length: 0\r\n\r\n"
        ).encode()
    )
    f = s.makefile("rb")
    # 跳过响应头
    while True:
        line = f.readline()
        if line in (b"\r\n", b"", b"\n"):
            break
    received = 0
    while received < CLIENT_RECV_TOKENS:
        line = f.readline()
        if not line:
            break
        if line.startswith(b"data:"):
            received += 1
    # 主动断开(模拟前端 abort / 用户关页面)
    f.close()
    s.close()
    return received


def run_once(cancel_upstream):
    GatewayHandler.cancel_upstream = cancel_upstream
    gw = ThreadingHTTPServer(("127.0.0.1", GATEWAY_PORT), GatewayHandler)
    t = threading.Thread(target=run_server, args=(gw,), daemon=True)
    t.start()

    recv = simulate_client(GATEWAY_PORT)
    # 等上游把该跑的跑完(bug 模式会一直跑到 TOTAL_TOKENS)
    time.sleep(TOTAL_TOKENS * GEN_INTERVAL + 1.0)
    gw.shutdown()
    gw.server_close()
    return recv


def main():
    upstream = ThreadingHTTPServer(("127.0.0.1", UPSTREAM_PORT), UpstreamHandler)
    threading.Thread(target=run_server, args=(upstream,), daemon=True).start()
    time.sleep(0.3)

    print("=" * 60)
    print("客户端策略:收到前 %d 个 token 就断开" % CLIENT_RECV_TOKENS)
    print("上游一次完整回答:%d 个 token" % TOTAL_TOKENS)
    print("=" * 60)

    recv_bug = run_once(cancel_upstream=False)
    recv_fix = run_once(cancel_upstream=True)

    upstream.shutdown()
    upstream.server_close()

    with RESULTS_LOCK:
        gen_bug = RESULTS.get("bug(不cancel上游)", -1)
        gen_fix = RESULTS.get("fix(cancel上游)", -1)

    print("\n结果对比:")
    print("-" * 60)
    print("现状 bug 模式(不 cancel 上游):")
    print("  客户端实收 : %d 个 token" % recv_bug)
    print("  上游实际生成: %d 个 token   ← 这些全额计费" % gen_bug)
    print("  纯浪费     : %d 个 output token" % max(gen_bug - recv_bug, 0))
    print("修复 fix 模式(cancel 上游):")
    print("  客户端实收 : %d 个 token" % recv_fix)
    print("  上游实际生成: %d 个 token" % gen_fix)
    print("  纯浪费     : %d 个 output token" % max(gen_fix - recv_fix, 0))
    print("-" * 60)
    if gen_bug > gen_fix:
        print("结论:客户端断开后,现状会让上游多生成 %d 个 token(继续计费),"
              "cancel 上游后可避免。" % (gen_bug - gen_fix))
    else:
        print("注意:两种模式差异不明显,可调大 TOTAL_TOKENS / 调慢 GEN_INTERVAL 再试。")
    print("\n说明:input(prompt)token 无论如何都已全额计费,本脚本演示的是"
          "断开后可省下的 output 部分。")


if __name__ == "__main__":
    main()
