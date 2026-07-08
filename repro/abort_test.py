import socket, ssl, json, time, sys, os
# 令牌从命令行参数或环境变量读取，勿硬编码
KEY = sys.argv[1] if len(sys.argv) > 1 else os.environ.get("NEWAPI_TOKEN", "sk-REPLACE_ME")
body=json.dumps({"model":"gpt-5.5","stream":True,
  "messages":[{"role":"user","content":"请写一篇约1500字的散文,主题是四季的变化,要写得详细优美。"}]})
req=("POST /v1/chat/completions HTTP/1.1\r\n"
     "Host: 127.0.0.1:3000\r\n"
     f"Authorization: Bearer {KEY}\r\n"
     "Content-Type: application/json\r\n"
     f"Content-Length: {len(body.encode())}\r\n"
     "Connection: close\r\n\r\n")+body
s=socket.create_connection(("127.0.0.1",3000),timeout=30)
s.sendall(req.encode())
t0=time.time()
buf=b""; chunks=0; abort_at=None
s.settimeout(30)
while True:
    data=s.recv(4096)
    if not data: break
    buf+=data
    chunks=buf.count(b"data:")
    if chunks>=50:
        abort_at=time.time()-t0
        print(f"收到约{chunks}个data帧,t={abort_at:.2f}s -> 强制关闭TCP(SO_LINGER=0,发RST)")
        # SO_LINGER=0 -> 立即 RST,模拟硬断开
        import struct
        s.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii',1,0))
        s.close()
        break
print(f"客户端已断开 @ ~{abort_at:.2f}s。上游若继续生成,预计还要跑 ~40s。")
