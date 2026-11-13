"""Two isolated gateway containers on 3000/3001; restore the dev container on exit.

Build .cache/stream-usage-repro/new-api for linux/amd64 first, then run this file.
Only local mock endpoints are used. Results and isolated SQLite DBs stay in .cache.
"""
import argparse
import http.client
import json
import os
from pathlib import Path
import socket
import sqlite3
import subprocess
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = Path(__file__).resolve().parents[2]
RUN = ROOT / ".cache" / "stream-usage-repro" / time.strftime("%Y%m%d-%H%M%S")
BINARY = ROOT / ".cache" / "stream-usage-repro" / "new-api"
MODEL = "claude-sonnet-4-20250514"
UP_KEY = "usagereproupstreamtoken00000000001"
DOWN_KEY = "usagereprobusinessstoken000000001"
STATE = {"input": 96, "cut": True, "complete": False, "lookups": 0}
PROXY_STARTED = threading.Event()


def docker(*args, check=True):
    result = subprocess.run(["docker", *args], text=True, encoding="utf-8", errors="replace",
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, check=check)
    return result.stdout.strip()


def request(port, path, body=None, key=None):
    headers = {"Content-Type": "application/json"}
    if key:
        headers["Authorization"] = "Bearer " + key
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(f"http://127.0.0.1:{port}{path}", data=data, headers=headers)
    with urllib.request.urlopen(req, timeout=30) as response:
        return json.load(response)


class Mock(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()

        def emit(event):
            data = ("event: " + event["type"] + "\ndata: " + json.dumps(event) + "\n\n").encode()
            self.wfile.write(f"{len(data):X}\r\n".encode() + data + b"\r\n")
            self.wfile.flush()

        emit({"type": "message_start", "message": {
            "id": "msg-repro", "type": "message", "role": "assistant", "model": MODEL,
            "content": [], "usage": {"input_tokens": STATE["input"], "output_tokens": 16,
                "cache_read_input_tokens": 896854, "cache_creation_input_tokens": 655,
                "cache_creation": {"ephemeral_5m_input_tokens": 655, "ephemeral_1h_input_tokens": 0}}}})
        time.sleep(STATE.get("delay", 0.2))
        if STATE["complete"]:
            emit({"type": "message_delta", "delta": {"stop_reason": "end_turn"},
                  "usage": {"output_tokens": 16}})
            emit({"type": "message_stop"})
            self.wfile.write(b"0\r\n\r\n")
            self.wfile.flush()
        else:
            # Invalid chunked ending: both gateway layers observe an abnormal stream.
            self.close_connection = True
            self.connection.shutdown(socket.SHUT_RDWR)


class CutProxy(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def forward(self):
        is_lookup = self.command == "GET" and "usage_by_request_id" in self.path
        if is_lookup:
            STATE["lookups"] += 1
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        headers = {k: v for k, v in self.headers.items()
                   if k.lower() not in ("host", "connection", "transfer-encoding")}
        conn = http.client.HTTPConnection("127.0.0.1", 3000, timeout=30)
        conn.request(self.command, self.path, body, headers)
        response = conn.getresponse()
        self.send_response(response.status)
        for key, value in response.getheaders():
            if key.lower() not in ("transfer-encoding", "connection", "content-length"):
                self.send_header(key, value)
        if self.command == "POST" and STATE["cut"]:
            self.send_header("Transfer-Encoding", "chunked")
            self.end_headers()
            if STATE.get("cancel_main"):
                # Read an actual frame, then cancel the request to the main gateway.
                response.read1(8192)
                conn.sock.shutdown(socket.SHUT_RDWR)
                conn.close()
                PROXY_STARTED.set()
                time.sleep(1.5)
                self.close_connection = True
                self.connection.shutdown(socket.SHUT_RDWR)
                return
            PROXY_STARTED.set()
            # Drain the main site's response, but deliver no frames to the business site.
            try:
                response.read()
            except http.client.IncompleteRead:
                pass
            self.close_connection = True
            self.connection.shutdown(socket.SHUT_RDWR)
        else:
            data = response.read()
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        conn.close()

    do_GET = forward
    do_POST = forward


def wait_ready(port):
    for _ in range(100):
        try:
            if request(port, "/api/status")["success"]:
                return
        except Exception:
            pass
        time.sleep(0.3)
    raise RuntimeError(f"gateway on {port} did not start")


def db_path(site):
    return RUN / site / "gateway.db"


def seed(site, key, base):
    with sqlite3.connect(db_path(site), timeout=10) as db:
        now = int(time.time())
        db.execute('INSERT INTO channels (type,key,status,name,base_url,models,"group",priority,weight,created_time) '
                   'VALUES (14,?,1,?,?,?,\'default\',0,0,?)', (key, site, base, MODEL, now))
        channel = db.execute("SELECT last_insert_rowid()").fetchone()[0]
        db.execute('INSERT INTO abilities ("group",model,channel_id,enabled,priority,weight) '
                   'VALUES (\'default\',?,?,1,0,0)', (MODEL, channel))
        token = UP_KEY if site == "main" else DOWN_KEY
        db.execute('INSERT INTO tokens (user_id,key,status,name,expired_time,remain_quota,unlimited_quota,"group",created_time,accessed_time) '
                   'VALUES (1,?,1,?,-1,100000000,1,\'default\',?,?)', (token, site, now, now))


def consume_logs(site):
    with sqlite3.connect(db_path(site), timeout=10) as db:
        db.row_factory = sqlite3.Row
        rows = db.execute("SELECT request_id,prompt_tokens,completion_tokens,quota,other FROM logs WHERE type=2 ORDER BY id").fetchall()
        return [dict(row, other=json.loads(row["other"])) for row in rows]


def run_case(name, input_tokens, complete, cut):
    STATE.update(input=input_tokens, complete=complete, cut=cut, lookups=0, delay=0.2, cancel_main=False)
    before_main, before_business = len(consume_logs("main")), len(consume_logs("business"))
    conn = http.client.HTTPConnection("127.0.0.1", 3001, timeout=30)
    payload = {"model": MODEL, "stream": True, "max_tokens": 100,
               "messages": [{"role": "user", "content": "hello " * 10000}]}
    conn.request("POST", "/v1/messages", json.dumps(payload),
                 {"Authorization": "Bearer " + DOWN_KEY, "Content-Type": "application/json"})
    response = conn.getresponse()
    body = response.read()
    assert response.status == 200, (response.status, body[:1000])
    conn.close()
    for _ in range(100):
        main, business = consume_logs("main"), consume_logs("business")
        if len(main) > before_main and len(business) > before_business:
            break
        time.sleep(0.1)
    assert len(main) == before_main + 1 and len(business) == before_business + 1, (main, business, body[:1000])
    main, business = main[-1], business[-1]
    for row in [main, business]:
        assert row["prompt_tokens"] == input_tokens, row
        assert row["completion_tokens"] == 16, row
        assert row["other"]["cache_tokens"] == 896854, row
        assert row["other"]["cache_creation_tokens_5m"] == 655, row
    assert business["quota"] == main["quota"], (main, business)
    if cut:
        assert STATE["lookups"] > 0
        assert business["other"]["admin_info"]["usage_backfilled_from_upstream"], business
        assert main["other"]["stream_status"]["end_reason"] == "scanner_error", main
        assert business["other"]["stream_status"]["end_reason"] == "scanner_error", business
    else:
        assert STATE["lookups"] == 0, STATE
    result = {"case": name, "lookup_calls": STATE["lookups"], "main": main, "business": business}
    print(json.dumps({"case": name, "input": input_tokens, "cache_read": 896854,
                      "cache_write": 655, "output": 16, "quota": business["quota"],
                      "lookup_calls": STATE["lookups"], "passed": True}), flush=True)
    return result


def run_client_gone_case(input_tokens, cancel_main):
    STATE.update(input=input_tokens, complete=False, cut=True, lookups=0,
                 delay=1.2, cancel_main=cancel_main)
    PROXY_STARTED.clear()
    before = {site: len(consume_logs(site)) for site in ("main", "business")}
    body = json.dumps({"model": MODEL, "stream": True, "max_tokens": 100,
                       "messages": [{"role": "user", "content": "hello " * 10000}]}).encode()
    client = socket.create_connection(("127.0.0.1", 3001), timeout=10)
    client.sendall(("POST /v1/messages HTTP/1.1\r\nHost: localhost:3001\r\n"
                    "Authorization: Bearer " + DOWN_KEY + "\r\nContent-Type: application/json\r\n"
                    f"Content-Length: {len(body)}\r\n\r\n").encode() + body)
    assert PROXY_STARTED.wait(10), "upstream request did not start"
    time.sleep(0.1)
    client.shutdown(socket.SHUT_RDWR)
    client.close()
    for _ in range(150):
        rows = {site: consume_logs(site) for site in before}
        if all(len(rows[site]) == count + 1 for site, count in before.items()):
            break
        time.sleep(0.1)
    main, business = rows["main"][-1], rows["business"][-1]
    assert all(len(rows[site]) == count + 1 for site, count in before.items()), rows
    assert business["other"]["stream_status"]["end_reason"] == "client_gone", business
    assert business["other"]["stream_status"]["end_error"] == "context canceled", business
    if cancel_main:
        assert main["other"]["stream_status"]["end_reason"] == "client_gone", main
        assert main["other"]["stream_status"]["end_error"] == "context canceled", main
    for row in (main, business):
        assert row["prompt_tokens"] == input_tokens, row
        assert row["completion_tokens"] == 16, row
        assert row["other"]["cache_tokens"] == 896854, row
        assert row["other"]["cache_creation_tokens_5m"] == 655, row
    assert business["quota"] == main["quota"], rows
    assert business["other"]["admin_info"]["usage_backfilled_from_upstream"], business
    result = {"case": "client_gone", "cancel_main": cancel_main, "lookup_calls": STATE["lookups"],
              "main": main, "business": business}
    print(json.dumps({"case": "client_gone", "cancel_main": cancel_main, "input": input_tokens,
                      "main_reason": main["other"]["stream_status"]["end_reason"],
                      "business_reason": business["other"]["stream_status"]["end_reason"],
                      "cache_read": 896854, "cache_write": 655, "output": 16,
                      "lookup_calls": STATE["lookups"], "passed": True}), flush=True)
    return result


def main():
    global RUN
    parser = argparse.ArgumentParser()
    parser.add_argument("--keep", action="store_true", help="Keep gateways and mock servers running for manual inspection")
    parser.add_argument("--attach", action="store_true", help="Reuse the existing test containers and preserve their logs")
    args = parser.parse_args()
    assert BINARY.is_file(), f"Build Linux binary first: {BINARY}"
    active = json.loads((RUN.parent / "active.json").read_text(encoding="utf-8")) if args.attach else None
    if active:
        RUN = Path(active["run"])
    RUN.mkdir(parents=True, exist_ok=True)
    names = ["usage-repro-main", "usage-repro-business"]
    existing = docker("ps", "--format", "{{.Names}}").splitlines()
    restore_dev = active["restore_dev"] if active else "new-api-dev" in existing
    for name in names:
        if not args.attach:
            assert not docker("ps", "-a", "--filter", "name=^/" + name + "$", "--format", "{{.Names}}"), name
    servers = [ThreadingHTTPServer(("0.0.0.0", 18081), Mock),
               ThreadingHTTPServer(("0.0.0.0", 18082), CutProxy)]
    for server in servers:
        threading.Thread(target=server.serve_forever, daemon=True).start()
    started = []
    try:
        if restore_dev and not args.attach:
            docker("stop", "new-api-dev")
        for site, port, name in zip(["main", "business"], [3000, 3001], names):
            if args.attach:
                wait_ready(port)
                continue
            (RUN / site).mkdir()
            docker("run", "-d", "--name", name, "--label", "purpose=stream-usage-repro",
                   "-p", f"127.0.0.1:{port}:3000", "-v", f"{BINARY}:/new-api:ro",
                   "-v", f"{RUN / site}:/data", "-e", "SQLITE_PATH=/data/gateway.db",
                   "-e", "BATCH_UPDATE_ENABLED=false", "-e", "MEMORY_CACHE_ENABLED=false",
                   "-e", "STREAMING_TIMEOUT=15", "-e", "TZ=Asia/Shanghai", "new-api-dev:local")
            started.append(name)
            wait_ready(port)
            setup = request(port, "/api/setup", {"username": "repro", "password": "ReproOnly_2026!",
                "confirmPassword": "ReproOnly_2026!", "SelfUseModeEnabled": True})
            assert setup["success"], setup
            seed(site, "mock-key" if site == "main" else UP_KEY,
                 "http://host.docker.internal:" + ("18081" if site == "main" else "18082"))
        if not args.attach:
            docker("restart", *names)
        wait_ready(3000)
        wait_ready(3001)
        results = [run_case("both_streams_interrupted", 96, False, True),
                   run_case("all_input_cached_and_interrupted", 0, False, True),
                   run_case("normal_stream_no_lookup", 96, True, False),
                   run_client_gone_case(96, False),
                   run_client_gone_case(96, True),
                   run_client_gone_case(0, True)]
        (RUN / "results.json").write_text(json.dumps(results, indent=2), encoding="utf-8")
        print("Report: " + str(RUN / "results.json"), flush=True)
        if args.keep:
            STATE.update(input=96, complete=False, cut=True, cancel_main=False, delay=0.2)
            active = {"pid": os.getpid(), "run": str(RUN), "containers": names,
                      "restore_dev": restore_dev, "ports": [3000, 3001]}
            (RUN.parent / "active.json").write_text(json.dumps(active, indent=2), encoding="utf-8")
            print("Kept running: main http://localhost:3000, business http://localhost:3001", flush=True)
            threading.Event().wait()
    finally:
        for name in started:
            (RUN / (name + ".log")).write_text(docker("logs", name, check=False), encoding="utf-8")
            docker("rm", "-f", name, check=False)
        if restore_dev and not args.attach:
            docker("start", "new-api-dev")
        for server in servers:
            server.shutdown()


if __name__ == "__main__":
    main()
