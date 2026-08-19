#!/usr/bin/env python3
"""
切断代理: 夹在 [下游 new-api] -> [上游 new-api] 之间。
把下游请求原样转发给上游, 并把上游的 SSE 流回吐给下游,
但在检测到「finish_reason」之后、usage 末帧到达之前, 主动切断与下游的连接。

效果: 下游 new-api 读不到末帧 usage -> 走本地估算(虚高);
      上游 new-api 不受影响, 完整读到 mock 的 usage -> 正常落库真实值。

关键: 上游连接由本代理继续读完(不 cancel), 保证上游 new-api 侧也正常收尾落库,
      从而复现"上游有真实值、下游没有"的对账场景。

env:
  PORT          监听端口 (默认 13003)
  UPSTREAM_BASE 上游 new-api 基址 (默认 http://repro-upstream:3000)
  CUT_MODE      切断策略: after_finish(默认) / after_n_chunks / never
  CUT_AFTER_N   after_n_chunks 模式下的帧数 (默认 3)
"""
import os
import socket
import threading
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

PORT = int(os.environ.get("PORT", "13003"))
UPSTREAM_BASE = os.environ.get("UPSTREAM_BASE", "http://repro-upstream:3000")
CUT_MODE = os.environ.get("CUT_MODE", "after_finish")
CUT_AFTER_N = int(os.environ.get("CUT_AFTER_N", "3"))

up = urlparse(UPSTREAM_BASE)
UP_HOST = up.hostname
UP_PORT = up.port or 80


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def _drain_upstream(self, resp):
        # 后台把上游剩余数据读完, 保证上游 new-api 侧正常收尾落库
        try:
            while True:
                b = resp.read(65536)
                if not b:
                    break
        except Exception:
            pass

    def do_GET(self):
        """透传 GET 到上游, 原样返回。
        下游的 usage 回查(/api/log/usage_by_request_id)走这里 ——
        生产中渠道 base_url 就是上游地址, 本代理需要同样可达, 否则回查打不到上游。
        """
        conn = http.client.HTTPConnection(UP_HOST, UP_PORT, timeout=30)
        fwd = {k: v for k, v in self.headers.items()
               if k.lower() not in ("host", "connection")}
        try:
            conn.request("GET", self.path, headers=fwd)
            resp = conn.getresponse()
            body = resp.read()
            self.send_response(resp.status)
            self.send_header("Content-Type", resp.getheader("Content-Type", "application/json"))
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except Exception as e:
            self.send_response(502)
            self.end_headers()
            try:
                self.wfile.write(str(e).encode())
            except Exception:
                pass
        finally:
            try:
                conn.close()
            except Exception:
                pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        body = self.rfile.read(length) if length else b""

        conn = http.client.HTTPConnection(UP_HOST, UP_PORT, timeout=300)
        fwd_headers = {k: v for k, v in self.headers.items()
                       if k.lower() not in ("host", "content-length", "connection")}
        fwd_headers["Content-Length"] = str(len(body))
        conn.request("POST", self.path, body=body, headers=fwd_headers)
        resp = conn.getresponse()

        self.send_response(resp.status)
        self.send_header("Content-Type", resp.getheader("Content-Type", "text/event-stream"))
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        # 透传上游 request-id, 让下游能记到 upstream_request_id
        for h in ("X-Oneapi-Request-Id", "X-Request-Id"):
            v = resp.getheader(h)
            if v:
                self.send_header(h, v)
        self.end_headers()

        buf = b""
        chunk_count = 0
        cut = False
        try:
            while True:
                data = resp.read(4096)
                if not data:
                    break
                buf += data
                # 按 SSE 事件切分
                while b"\n\n" in buf:
                    evt, buf = buf.split(b"\n\n", 1)
                    evt_full = evt + b"\n\n"
                    low = evt.lower()

                    if CUT_MODE == "after_finish" and b"finish_reason" in low \
                            and b'"finish_reason":null' not in low.replace(b" ", b""):
                        # 先把 finish 帧发给下游, 然后切断(usage 帧不发)
                        self._safe_write(evt_full)
                        cut = True
                        break
                    if CUT_MODE == "after_n_chunks" and chunk_count >= CUT_AFTER_N:
                        cut = True
                        break

                    self._safe_write(evt_full)
                    chunk_count += 1
                if cut:
                    break
        finally:
            if cut:
                # 硬切断与下游的连接: usage 末帧不会到达下游
                try:
                    self.connection.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER,
                                               b"\x01\x00\x00\x00\x00\x00\x00\x00")
                    self.connection.close()
                except Exception:
                    pass
                # 上游剩余数据继续读完, 让上游 new-api 正常落库真实 usage
                t = threading.Thread(target=self._drain_upstream, args=(resp,), daemon=True)
                t.start()
                t.join(timeout=300)
            else:
                try:
                    conn.close()
                except Exception:
                    pass

    def _safe_write(self, data):
        try:
            self.wfile.write(data)
            self.wfile.flush()
        except Exception:
            pass


if __name__ == "__main__":
    print(f"cut proxy on :{PORT} -> {UPSTREAM_BASE} mode={CUT_MODE}", flush=True)
    ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
