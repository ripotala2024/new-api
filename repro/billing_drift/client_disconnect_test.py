#!/usr/bin/env python3
"""
复现:客户端主动断开导致的虚高计费

流程:
1. 发流式请求到下游
2. 读前 N 帧后主动关闭连接(模拟客户端中途断开)
3. 等上游落库
4. 对比两库日志:下游应虚高估算,上游应有真实80万

这更贴近生产 client_gone 的真实场景。
"""
import http.client
import json
import subprocess
import time

DOWN = "localhost:13000"
DOWN_KEY = "sk-downstreamtok00000000000000000000"


def q_db(db_name, sql):
    """查指定库,返回单列结果"""
    out = subprocess.run(
        ["docker", "exec", "repro-pg", "psql", "-U", "root",
         "-d", db_name, "-tAc", sql],
        capture_output=True, text=True, timeout=10)
    return out.stdout.strip()


def client_disconnect_test(read_frames=3):
    """发流式请求,读几帧后主动断开"""
    conn = http.client.HTTPConnection(DOWN, timeout=60)
    body = json.dumps({
        "model": "repro-model",
        "messages": [{"role": "user", "content": "long response test for disconnect"}],
        "stream": True
    })
    headers = {
        "Content-Type": "application/json",
        "Authorization": "Bearer " + DOWN_KEY,
    }

    try:
        conn.request("POST", "/v1/chat/completions", body=body, headers=headers)
        resp = conn.getresponse()
        down_req_id = resp.getheader("X-Request-Id") or resp.getheader("X-Oneapi-Request-Id")

        print(f"[*] 下游请求ID: {down_req_id}")
        print(f"[*] 响应状态: {resp.status} {resp.reason}")

        # 读前 N 帧
        for i in range(read_frames):
            line = resp.readline()
            if line:
                print(f"    帧{i+1}: {line[:60].decode(errors='ignore')}...")
            else:
                break

        # 主动关闭连接(模拟客户端断开)
        print(f"[*] 读了 {read_frames} 帧后主动关闭连接...")
        conn.close()
        t_disconnect = time.time()

        # 等下游日志落库
        time.sleep(1)

        # 拿 upstream_request_id
        up_req_id = None
        for _ in range(50):
            if down_req_id:
                sql = f"SELECT upstream_request_id FROM logs WHERE type=2 AND request_id='{down_req_id}' LIMIT 1;"
                up_req_id = q_db("new-api-downstream", sql)
            if up_req_id:
                break
            time.sleep(0.05)

        if not up_req_id:
            print(f"[!] 下游日志未出现 down_req_id={down_req_id}")
            return

        print(f"[*] 上游请求ID: {up_req_id}")

        # 轮询上游日志
        up_logged = False
        for _ in range(100):
            sql = f"SELECT id FROM logs WHERE type=2 AND request_id='{up_req_id}' LIMIT 1;"
            if q_db("new-api-upstream", sql):
                up_logged = True
                break
            time.sleep(0.05)

        if not up_logged:
            print(f"[!] 上游日志 5s 内未出现")
            return

        # 对比两库
        print("\n[+] 下游日志(应虚高估算):")
        sql = (f"SELECT prompt_tokens,completion_tokens,quota,"
               f"left(other,80) FROM logs WHERE type=2 AND request_id='{down_req_id}';")
        print("   ", q_db("new-api-downstream", sql))

        print("[+] 上游日志(应真实80万):")
        sql = (f"SELECT prompt_tokens,completion_tokens,quota,"
               f"left(other,80) FROM logs WHERE type=2 AND request_id='{up_req_id}';")
        print("   ", q_db("new-api-upstream", sql))

        print("\n[√] 复现完成:客户端主动断开 → 下游本地估算 vs 上游真实值")

    except Exception as e:
        print(f"[!] ERR {type(e).__name__}: {str(e)[:200]}")
        conn.close()


if __name__ == "__main__":
    print("=== 客户端主动断开复现测试 ===\n")
    client_disconnect_test(read_frames=5)
