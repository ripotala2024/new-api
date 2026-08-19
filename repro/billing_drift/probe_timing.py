#!/usr/bin/env python3
"""
时序探针: 验证"下游结算瞬间, 上游真实日志是否已落库"。

流程:
1. 调下游流式(经切断代理), 记录下游响应结束的墙钟时间 t_down_done。
2. 从下游响应/库里拿到 upstream_request_id。
3. 高频(每 20ms)轮询上游库, 查该 upstream_request_id 对应日志(上游 request_id)是否出现,
   记录首次出现墙钟时间 t_up_logged。
4. 输出 delta = t_up_logged - t_down_done:
   - delta > 0: 上游比下游晚落库 => 同步回查会查空(需异步)。
   - delta <= 0: 上游已先落库 => 同步回查可行。

用法: python repro/billing_drift/probe_timing.py [次数]
"""
import json
import subprocess
import sys
import time
import urllib.request

DOWN = "http://localhost:13000"
DOWN_KEY = "sk-downstreamtok00000000000000000000"


def q_upstream(upstream_req_id):
    """查上游库中 request_id=upstream_req_id 的消费日志 id, 无则返回 None"""
    sql = (f"SELECT id FROM logs WHERE type=2 AND request_id='{upstream_req_id}' "
           f"ORDER BY id DESC LIMIT 1;")
    out = subprocess.run(
        ["docker", "exec", "repro-pg", "psql", "-U", "root",
         "-d", "new-api-upstream", "-tAc", sql],
        capture_output=True, text=True, timeout=10)
    v = out.stdout.strip()
    return v if v else None


def q_downstream_upreqid(down_req_id):
    sql = (f"SELECT upstream_request_id FROM logs WHERE type=2 AND request_id='{down_req_id}' "
           f"ORDER BY id DESC LIMIT 1;")
    out = subprocess.run(
        ["docker", "exec", "repro-pg", "psql", "-U", "root",
         "-d", "new-api-downstream", "-tAc", sql],
        capture_output=True, text=True, timeout=10)
    v = out.stdout.strip()
    return v if v else None


def one_round(i):
    body = json.dumps({"model": "repro-model",
                       "messages": [{"role": "user", "content": f"round {i} please respond in detail"}],
                       "stream": True}).encode()
    req = urllib.request.Request(DOWN + "/v1/chat/completions", data=body,
                                 headers={"Content-Type": "application/json",
                                          "Authorization": "Bearer " + DOWN_KEY},
                                 method="POST")
    resp = urllib.request.urlopen(req, timeout=60)
    down_req_id = resp.headers.get("X-Oneapi-Request-Id") or resp.headers.get("X-Request-Id")
    _ = resp.read()
    t_down_done = time.time()  # 下游响应结束(≈下游结算完成)

    # 拿 upstream_request_id: 先等下游日志落库(下游自己也异步写), 再取
    up_req_id = None
    for _ in range(100):
        if down_req_id:
            up_req_id = q_downstream_upreqid(down_req_id)
        if up_req_id:
            break
        time.sleep(0.02)

    if not up_req_id:
        return f"[{i}] 未拿到 upstream_request_id (down_req_id={down_req_id})"

    # 轮询上游库
    t_up_logged = None
    t_start_poll = time.time()
    for _ in range(250):  # 最多等 5s
        if q_upstream(up_req_id):
            t_up_logged = time.time()
            break
        time.sleep(0.02)

    if t_up_logged is None:
        return f"[{i}] 上游日志 5s 内未出现 up_req_id={up_req_id[:20]}"

    delta = t_up_logged - t_down_done
    verdict = "上游晚落库(需异步)" if delta > 0.05 else "上游已就绪(同步可行)"
    return (f"[{i}] delta={delta*1000:+.0f}ms  "
            f"轮询耗时={ (t_up_logged-t_start_poll)*1000:.0f}ms  {verdict}  "
            f"up_req_id={up_req_id[:16]}")


if __name__ == "__main__":
    n = int(sys.argv[1]) if len(sys.argv) > 1 else 5
    print(f"=== 时序探针 x{n} ===")
    for i in range(1, n + 1):
        try:
            print(one_round(i), flush=True)
        except Exception as e:
            print(f"[{i}] ERR {type(e).__name__}: {str(e)[:150]}", flush=True)
        time.sleep(0.5)
