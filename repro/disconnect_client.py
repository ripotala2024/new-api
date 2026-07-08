#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
模拟"前端 abort / 用户关页 / 短超时"的客户端:
向本地 new-api(:3000)发流式请求,收到前 N 个 token 就立刻断开连接。
用裸 socket 以便精确控制"收几个就断"。
"""
import socket
import sys
import time

NEW_API_HOST = "127.0.0.1"
NEW_API_PORT = 3000
TOKEN = sys.argv[1] if len(sys.argv) > 1 else "sk-REPLACE_ME"
MODEL = "repro-model"
RECV_TOKENS = int(sys.argv[2]) if len(sys.argv) > 2 else 3  # 收几个 token 就断

body = (
    '{"model":"%s","stream":true,"messages":[{"role":"user","content":"hello repro"}]}'
    % MODEL
)
req = (
    "POST /v1/chat/completions HTTP/1.1\r\n"
    "Host: %s:%d\r\n"
    "Authorization: Bearer %s\r\n"
    "Content-Type: application/json\r\n"
    "Content-Length: %d\r\n"
    "Connection: close\r\n\r\n%s"
) % (NEW_API_HOST, NEW_API_PORT, TOKEN, len(body), body)

s = socket.create_connection((NEW_API_HOST, NEW_API_PORT))
s.sendall(req.encode())
s.settimeout(10)

buf = b""
received = 0
print("[客户端] 已发起流式请求,策略:收到 %d 个 token 后主动断开" % RECV_TOKENS, flush=True)
try:
    while received < RECV_TOKENS:
        chunk = s.recv(4096)
        if not chunk:
            break
        buf += chunk
        # 数收到的 SSE data 行(粗略:每个 "data:" 记一次)
        while b"\n" in buf:
            line, buf = buf.split(b"\n", 1)
            ls = line.strip()
            if ls.startswith(b"data:") and b"[DONE]" not in ls and b"delta" in ls:
                received += 1
                if received <= RECV_TOKENS:
                    print("[客户端] 收到第 %d 个 token 分片" % received, flush=True)
                if received >= RECV_TOKENS:
                    break
except socket.timeout:
    print("[客户端] 接收超时", flush=True)

print("[客户端] 收够 %d 个,立即断开连接(模拟 abort)" % received, flush=True)
s.close()
# 给 new-api 和上游一点时间反应
time.sleep(0.2)
