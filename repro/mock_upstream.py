#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
可观测的 mock 上游:OpenAI 兼容 /v1/chat/completions 流式接口。
慢速吐 token;连接被关(new-api cancel 上游)即停止,并打印"实际生成了多少"。
用于证明:客户端断开后,上游是否继续生成(继续计费)取决于 new-api 是否 cancel。
"""
import json
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = 8801
TOTAL_TOKENS = 200        # 一次完整回答的 token 数
GEN_INTERVAL = 0.05      # 每 token 间隔(秒),放慢以便客户端来得及断开
MODEL = "repro-model"


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0) or 0)
        body = self.rfile.read(length) if length else b""
        try:
            req = json.loads(body or b"{}")
        except Exception:
            req = {}
        is_stream = bool(req.get("stream"))
        rid = self.headers.get("X-Request-Id", "-")
        print("\n[上游] 收到请求 stream=%s model=%s reqid=%s" % (is_stream, req.get("model"), rid), flush=True)

        if not is_stream:
            self._non_stream()
            return

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "keep-alive")
        self.end_headers()

        generated = 0
        stopped_by_disconnect = False
        for i in range(TOTAL_TOKENS):
            chunk = {
                "id": "chatcmpl-repro",
                "object": "chat.completion.chunk",
                "model": MODEL,
                "choices": [{"index": 0, "delta": {"content": "tok%d " % i}, "finish_reason": None}],
            }
            payload = "data: %s\n\n" % json.dumps(chunk)
            try:
                self.wfile.write(payload.encode())
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError, OSError):
                stopped_by_disconnect = True
                break
            generated = i + 1
            time.sleep(GEN_INTERVAL)

        if not stopped_by_disconnect:
            # 正常收尾:带 usage(prompt 固定演示值,completion=实际生成数)
            final = {
                "id": "chatcmpl-repro",
                "object": "chat.completion.chunk",
                "model": MODEL,
                "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 100, "completion_tokens": generated,
                          "total_tokens": 100 + generated},
            }
            try:
                self.wfile.write(("data: %s\n\n" % json.dumps(final)).encode())
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
            except OSError:
                stopped_by_disconnect = True

        tag = "被断开而停止" if stopped_by_disconnect else "自然吐完"
        print("[上游] 本次实际生成 completion token = %d (%s)" % (generated, tag), flush=True)
        print("[上游] >>> 这 %d 个 token 就是上游真实产出;客户端可能只收了前几个" % generated, flush=True)

    def _non_stream(self):
        resp = {
            "id": "chatcmpl-repro",
            "object": "chat.completion",
            "model": MODEL,
            "choices": [{"index": 0, "message": {"role": "assistant", "content": "ok"},
                         "finish_reason": "stop"}],
            "usage": {"prompt_tokens": 100, "completion_tokens": 5, "total_tokens": 105},
        }
        data = json.dumps(resp).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    srv = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)
    print("mock 上游启动: http://127.0.0.1:%d  (每 token %.0fms, 共 %d)" % (PORT, GEN_INTERVAL * 1000, TOTAL_TOKENS), flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
