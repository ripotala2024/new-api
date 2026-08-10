#!/usr/bin/env python3
"""
mock 真上游: OpenAI 兼容流式 /v1/chat/completions。
完整返回内容帧 + 末帧 usage(带一个可辨识的真实 prompt_tokens),
用来让"上游 new-api"能正常读到 usage 并落库真实值。

真实输入 token 通过响应里的固定值 REAL_PROMPT_TOKENS 体现,
与下游本地估算值形成可区分的落差。

env:
  PORT               监听端口 (默认 18080)
  REAL_PROMPT_TOKENS 末帧上报的真实 prompt_tokens (默认 800000)
  CONTENT_CHUNKS     内容帧数量 (默认 5)
  CHUNK_DELAY_MS     每帧间隔毫秒 (默认 100)
"""
import json
import os
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ.get("PORT", "18080"))
REAL_PROMPT_TOKENS = int(os.environ.get("REAL_PROMPT_TOKENS", "800000"))
CONTENT_CHUNKS = int(os.environ.get("CONTENT_CHUNKS", "5"))
CHUNK_DELAY_MS = int(os.environ.get("CHUNK_DELAY_MS", "100"))

MODEL = "repro-model"


def sse(obj):
    return ("data: " + json.dumps(obj, separators=(",", ":")) + "\n\n").encode()


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length) if length else b"{}"
        try:
            req = json.loads(raw or b"{}")
        except Exception:
            req = {}
        stream = bool(req.get("stream"))

        if not stream:
            body = json.dumps({
                "id": "chatcmpl-repro",
                "object": "chat.completion",
                "model": MODEL,
                "choices": [{"index": 0, "finish_reason": "stop",
                             "message": {"role": "assistant", "content": "hello from mock"}}],
                "usage": {"prompt_tokens": REAL_PROMPT_TOKENS,
                          "completion_tokens": 20,
                          "total_tokens": REAL_PROMPT_TOKENS + 20},
            }).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return

        # 流式: chunked SSE
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "keep-alive")
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()

        def write_chunk(data: bytes):
            self.wfile.write(("%X\r\n" % len(data)).encode() + data + b"\r\n")
            self.wfile.flush()

        # role 帧
        write_chunk(sse({"id": "chatcmpl-repro", "object": "chat.completion.chunk",
                         "model": MODEL,
                         "choices": [{"index": 0, "delta": {"role": "assistant"}}]}))
        # 内容帧
        for i in range(CONTENT_CHUNKS):
            time.sleep(CHUNK_DELAY_MS / 1000.0)
            write_chunk(sse({"id": "chatcmpl-repro", "object": "chat.completion.chunk",
                             "model": MODEL,
                             "choices": [{"index": 0, "delta": {"content": f"tok{i} "}}]}))
        # finish 帧
        write_chunk(sse({"id": "chatcmpl-repro", "object": "chat.completion.chunk",
                         "model": MODEL,
                         "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]}))
        # usage 末帧(真实输入)
        write_chunk(sse({"id": "chatcmpl-repro", "object": "chat.completion.chunk",
                         "model": MODEL, "choices": [],
                         "usage": {"prompt_tokens": REAL_PROMPT_TOKENS,
                                   "completion_tokens": CONTENT_CHUNKS,
                                   "total_tokens": REAL_PROMPT_TOKENS + CONTENT_CHUNKS}}))
        # [DONE]
        write_chunk(b"data: [DONE]\n\n")
        # 结束 chunked
        self.wfile.write(b"0\r\n\r\n")
        self.wfile.flush()


if __name__ == "__main__":
    print(f"mock upstream on :{PORT} real_prompt_tokens={REAL_PROMPT_TOKENS}", flush=True)
    ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
