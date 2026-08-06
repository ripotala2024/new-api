#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""tv-dev.py — token-viewer 本地开发环境快速启停（跨平台：macOS / Linux / Windows）。

对齐 ops-site 的 ops-dev.py 形态：纯 Python3 + psutil，Windows 可直接跑。

服务：
  token-viewer  go run ./cmd/token-viewer   （端口 TV_PORT，默认 3003，env 从 .env 注入）
  web           bun run dev  @ web/         （Vite 热更新，端口 5174，/api 代理到后端）

服务组：
  tv   = [token-viewer]          （缺省）
  web  = [web]
  all  = [token-viewer, web]

用法：
  python tv-dev.py up              只启动 token-viewer
  python tv-dev.py up all          后端 + 前端热更新
  python tv-dev.py down [组/服务]
  python tv-dev.py restart [组/服务]
  python tv-dev.py status
  python tv-dev.py logs <服务>
  python tv-dev.py build           构建前端到 embed 目录（不启服务）

运行期文件（PID/日志）落在 token-viewer/.tv-dev/，已加入 .gitignore。

注意：
  - 启动前必须有 .env（从 .env.example 复制），至少配置 TV_STATIONS。
  - TV_STATIONS 里的管理员 SK 是主站 users.access_token，不是 tokens 表 API key。
  - 前端 dev 固定 5174，避免与主站 classic（5173）冲突。
"""
from __future__ import annotations

import argparse
import os
import re
import socket
import subprocess
import sys
import time
from pathlib import Path
from urllib.error import URLError
from urllib.request import urlopen

try:
    import psutil
except ImportError:
    sys.exit(
        "缺少依赖 psutil。请先安装：\n"
        "  pip install psutil\n"
        "（用于跨平台进程树管理与端口清理）"
    )

# ---------------------------------------------------------------------------
# 路径
# ---------------------------------------------------------------------------
SCRIPT_DIR = Path(__file__).resolve().parent  # token-viewer/
RUNTIME_DIR = SCRIPT_DIR / ".tv-dev"
ENV_FILE = SCRIPT_DIR / ".env"
ENV_EXAMPLE = SCRIPT_DIR / ".env.example"
STATIC_INDEX = SCRIPT_DIR / "internal" / "feature" / "viewer" / "static" / "index.html"
WEB_DIR = SCRIPT_DIR / "web"

# 前端热更新端口：避开主站 classic 的 5173
WEB_DEV_PORT = 5174


# ---------------------------------------------------------------------------
# .env 解析
# ---------------------------------------------------------------------------
def _load_dotenv(path: Path) -> dict:
    """解析 .env，支持 KEY=VALUE、# 注释、双/单引号、引号内多行。

    不处理 shell 展开 / 变量引用；够用即可。返回的 dict 只含 .env 里声明的键。
    """
    if not path.exists():
        return {}
    text = path.read_text(encoding="utf-8", errors="ignore")
    env: dict[str, str] = {}
    i = 0
    n = len(text)
    while i < n:
        # 跳过空白行
        while i < n and text[i] in "\r\n":
            i += 1
        if i >= n:
            break
        # 整行注释
        if text[i] == "#":
            while i < n and text[i] not in "\r\n":
                i += 1
            continue
        # KEY=
        m = re.match(r"([A-Za-z_][A-Za-z0-9_]*)\s*=\s*", text[i:])
        if not m:
            # 无法识别的行，跳到下一行
            while i < n and text[i] not in "\r\n":
                i += 1
            continue
        key = m.group(1)
        i += m.end()
        if i >= n:
            env[key] = ""
            break
        # 引号值（可多行）
        if text[i] in "\"'":
            quote = text[i]
            i += 1
            buf = []
            while i < n and text[i] != quote:
                if text[i] == "\\" and i + 1 < n:
                    buf.append(text[i + 1])
                    i += 2
                    continue
                buf.append(text[i])
                i += 1
            if i < n and text[i] == quote:
                i += 1
            env[key] = "".join(buf)
        else:
            # 裸值：到行尾或行内 # 注释
            start = i
            while i < n and text[i] not in "\r\n":
                if text[i] == "#" and (i == start or text[i - 1].isspace()):
                    break
                i += 1
            env[key] = text[start:i].rstrip()
    return env


def _merged_env() -> dict:
    """进程环境 + .env 覆盖。"""
    env = os.environ.copy()
    env.update(_load_dotenv(ENV_FILE))
    return env


def _tv_port(env: dict | None = None) -> int:
    env = env or _merged_env()
    raw = (env.get("TV_PORT") or "3003").strip()
    return int(raw) if raw.isdigit() else 3003


def _require_env():
    if not ENV_FILE.exists():
        sys.exit(
            f"缺少 {ENV_FILE.name}。\n"
            f"  cp {ENV_EXAMPLE.name} {ENV_FILE.name}\n"
            f"然后填入 TV_STATIONS（格式见 .env.example）。\n"
            f"注意：管理员 SK 是主站 users.access_token，不是 tokens 表的 API key。"
        )
    env = _load_dotenv(ENV_FILE)
    if not env.get("TV_STATIONS", "").strip():
        sys.exit(f"{ENV_FILE.name} 里 TV_STATIONS 为空，无法启动。")


# ---------------------------------------------------------------------------
# 服务定义
# ---------------------------------------------------------------------------
def _services() -> dict:
    env = _merged_env()
    return {
        "token-viewer": {
            "cmd": ["go", "run", "./cmd/token-viewer"],
            "cwd": SCRIPT_DIR,
            "port": _tv_port(env),
            "probe": "/",
            "env": env,
            # 后端需要 embed 产物；缺失时 up 前自动 build
            "need_static": True,
        },
        "web": {
            # 强制绑 127.0.0.1：macOS 上 vite 默认常只听 [::1]，
            # 健康探测与代理用 127.0.0.1 会 Connection refused。
            "cmd": [
                "bun", "run", "dev", "--",
                "--host", "127.0.0.1",
                "--port", str(WEB_DEV_PORT),
                "--strictPort",
            ],
            "cwd": WEB_DIR,
            "port": WEB_DEV_PORT,
            "probe": "/",
            "env": env,
            "need_static": False,
        },
    }


GROUPS = {
    "tv": ["token-viewer"],
    "web": ["web"],
    "all": ["token-viewer", "web"],
}


def _pid_file(name: str) -> Path:
    return RUNTIME_DIR / f"{name}.pid"


def _log_file(name: str) -> Path:
    return RUNTIME_DIR / f"{name}.log"


# ---------------------------------------------------------------------------
# 进程辅助（跨平台，与 ops-dev 同构）
# ---------------------------------------------------------------------------
def _read_pid(name: str):
    f = _pid_file(name)
    if not f.exists():
        return None
    try:
        return int(f.read_text().strip())
    except (ValueError, OSError):
        return None


def _alive(pid) -> bool:
    return (
        pid is not None
        and psutil.pid_exists(pid)
        and psutil.Process(pid).status() != psutil.STATUS_ZOMBIE
    )


def _kill_tree(pid: int, timeout: float = 8.0):
    try:
        parent = psutil.Process(pid)
    except psutil.NoSuchProcess:
        return
    procs = parent.children(recursive=True)
    procs.append(parent)
    for p in procs:
        try:
            p.terminate()
        except psutil.NoSuchProcess:
            pass
    _, alive = psutil.wait_procs(procs, timeout=timeout)
    for p in alive:
        try:
            p.kill()
        except psutil.NoSuchProcess:
            pass


def _port_listeners_syscmd(port: int):
    pids = set()
    try:
        if os.name == "nt":
            out = subprocess.run(
                ["netstat", "-ano", "-p", "TCP"],
                capture_output=True, text=True, timeout=5,
            ).stdout
            for line in out.splitlines():
                parts = line.split()
                if (
                    len(parts) >= 5
                    and parts[3] == "LISTENING"
                    and parts[1].endswith(f":{port}")
                    and parts[-1].isdigit()
                ):
                    pids.add(int(parts[-1]))
        else:
            out = subprocess.run(
                ["lsof", "-ti", f"tcp:{port}", "-sTCP:LISTEN"],
                capture_output=True, text=True, timeout=5,
            ).stdout
            for line in out.split():
                if line.isdigit():
                    pids.add(int(line))
    except (FileNotFoundError, subprocess.SubprocessError):
        pass
    return pids


def _port_listeners(port: int):
    pids = set()
    for proc in psutil.process_iter(["pid"]):
        try:
            for c in proc.net_connections(kind="inet"):
                if c.status == psutil.CONN_LISTEN and c.laddr and c.laddr.port == port:
                    pids.add(proc.pid)
                    break
        except (psutil.NoSuchProcess, psutil.AccessDenied):
            continue
    pids.update(_port_listeners_syscmd(port))
    return list(pids)


def _free_port(port: int):
    for pid in _port_listeners(port):
        print(f"  端口 {port} 被 pid={pid} 占用，清理…")
        _kill_tree(pid, timeout=4.0)


def _http_code(port: int, path: str, timeout: float = 1.5):
    try:
        with urlopen(f"http://127.0.0.1:{port}{path}", timeout=timeout) as r:
            return r.getcode()
    except URLError as e:
        return f"err({e.reason})"
    except Exception as e:  # noqa: BLE001
        return f"err({type(e).__name__})"


def _port_open(port: int) -> bool:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(0.4)
        return s.connect_ex(("127.0.0.1", port)) == 0


# ---------------------------------------------------------------------------
# 前端构建
# ---------------------------------------------------------------------------
def _ensure_web_deps():
    if not (WEB_DIR / "node_modules").exists():
        print("[web] 安装依赖：bun install")
        r = subprocess.run(["bun", "install"], cwd=str(WEB_DIR))
        if r.returncode != 0:
            sys.exit("bun install 失败")


def cmd_build(_args=None):
    """把 web/ 构建到 internal/feature/viewer/static/，供 go:embed 使用。"""
    if not WEB_DIR.exists():
        sys.exit(f"前端目录不存在：{WEB_DIR}")
    _ensure_web_deps()
    print("[web] bun run build → internal/feature/viewer/static/")
    r = subprocess.run(["bun", "run", "build"], cwd=str(WEB_DIR))
    if r.returncode != 0:
        sys.exit("前端构建失败")
    if not STATIC_INDEX.exists():
        sys.exit(f"构建完成但未找到 {STATIC_INDEX}")
    print(f"[web] OK  {STATIC_INDEX}")


def _ensure_static_for_backend():
    if STATIC_INDEX.exists():
        return
    print("[token-viewer] 未发现前端产物，先执行 build…")
    cmd_build()


# ---------------------------------------------------------------------------
# 命令实现
# ---------------------------------------------------------------------------
def _resolve_targets(tokens, default: str):
    svcs = _services()
    if not tokens:
        tokens = [default]
    ordered = []
    for tok in tokens:
        if tok in GROUPS:
            names = GROUPS[tok]
        elif tok in svcs:
            names = [tok]
        else:
            sys.exit(
                f"未知目标 '{tok}'。可选组：{', '.join(GROUPS)}；"
                f"服务：{', '.join(svcs)}"
            )
        for n in names:
            if n not in ordered:
                ordered.append(n)
    return ordered


def _start_one(name: str):
    svc = _services()[name]
    pid = _read_pid(name)
    if _alive(pid):
        print(f"[{name}] 已在运行 (pid={pid})")
        return
    cwd = svc["cwd"]
    if not cwd.exists():
        print(f"[{name}] 跳过：目录不存在 {cwd}")
        return
    if svc.get("need_static"):
        _ensure_static_for_backend()
    if name == "web":
        _ensure_web_deps()
    _free_port(svc["port"])
    RUNTIME_DIR.mkdir(exist_ok=True)
    log = _log_file(name)
    print(f"[{name}] 启动：{' '.join(svc['cmd'])}  (cwd={cwd}, port={svc['port']})")
    kwargs = {}
    if os.name == "nt":
        kwargs["creationflags"] = subprocess.CREATE_NEW_PROCESS_GROUP
    else:
        kwargs["start_new_session"] = True
    with open(log, "ab") as lf:
        lf.write(f"\n===== {time.strftime('%Y-%m-%d %H:%M:%S')} start =====\n".encode())
        lf.flush()
        proc = subprocess.Popen(
            svc["cmd"],
            cwd=str(cwd),
            env=svc.get("env") or os.environ.copy(),
            stdout=lf,
            stderr=subprocess.STDOUT,
            stdin=subprocess.DEVNULL,
            **kwargs,
        )
    _pid_file(name).write_text(str(proc.pid))
    print(f"[{name}] pid={proc.pid}  日志：{log}")


def _wait_health(names, settle=2.0):
    time.sleep(settle)
    svcs = _services()
    print("\n启动结果：")
    for name in names:
        svc = svcs[name]
        pid = _read_pid(name)
        if not _alive(pid):
            print(f"  [{name}] 进程已退出，检查 {_log_file(name)}")
            continue
        port, probe = svc["port"], svc["probe"]
        if _port_open(port):
            print(
                f"  [{name}] OK  pid={pid}  http://localhost:{port}{probe} "
                f"-> {_http_code(port, probe)}"
            )
        else:
            print(
                f"  [{name}] pid={pid} 运行中，端口 {port} 尚未就绪"
                f"（首次 go run/bun 编译较慢，稍后用 status 复查）"
            )


def cmd_up(args):
    _require_env()
    names = _resolve_targets(args.targets, default="tv")
    print(f"启动目标：{', '.join(names)}\n")
    for name in names:
        _start_one(name)
    # go run 首次编译稍慢，多等一会
    settle = 4.0 if "token-viewer" in names else 2.0
    _wait_health(names, settle=settle)


def cmd_down(args):
    names = _resolve_targets(args.targets, default="all")
    print(f"停止目标：{', '.join(names)}")
    for name in names:
        pid = _read_pid(name)
        if _alive(pid):
            print(f"[{name}] 停止 (pid={pid})…")
            _kill_tree(pid)
            print(f"[{name}] 已停止")
        else:
            port = _services()[name]["port"]
            if _port_listeners(port):
                print(f"[{name}] PID 失效，但端口 {port} 仍占用，清理…")
                _free_port(port)
            else:
                print(f"[{name}] 未在运行")
        _pid_file(name).unlink(missing_ok=True)


def cmd_restart(args):
    # restart 默认 all，避免只重启后端漏前端
    if not args.targets:
        args.targets = ["all"]
    cmd_down(args)
    time.sleep(1.0)
    cmd_up(args)


def cmd_status(_args):
    svcs = _services()
    print(f"{'服务':<16}{'状态':<10}{'PID':<10}{'端口':<8}探测")
    print("-" * 60)
    for name, svc in svcs.items():
        pid = _read_pid(name)
        port = svc["port"]
        if _alive(pid):
            probe = _http_code(port, svc["probe"]) if _port_open(port) else "端口未开"
            print(f"{name:<16}{'运行中':<8}{str(pid):<10}{str(port):<8}{probe}")
        elif _port_open(port):
            ext = _port_listeners(port)
            ext_s = ext[0] if ext else "?"
            print(
                f"{name:<16}{'外部占用':<7}{str(ext_s):<10}{str(port):<8}"
                f"非本脚本托管（down 可清理）"
            )
        else:
            print(f"{name:<16}{'已停止':<8}{'-':<10}{str(port):<8}-")
    # 配置提示
    if not ENV_FILE.exists():
        print(f"\n提示：尚未创建 {ENV_FILE.name}，up 前请 cp {ENV_EXAMPLE.name} {ENV_FILE.name}")
    elif not STATIC_INDEX.exists():
        print("\n提示：前端产物缺失，up token-viewer 时会自动 build，也可先跑 build")


def cmd_logs(args):
    name = args.service
    if name not in _services():
        sys.exit(f"未知服务 '{name}'。可选：{', '.join(_services())}")
    log = _log_file(name)
    if not log.exists():
        sys.exit(f"日志不存在：{log}（该服务可能还没启动过）")
    print(f"== 跟踪 {log}（Ctrl-C 退出）==")
    try:
        with open(log, "r", encoding="utf-8", errors="ignore") as f:
            lines = f.readlines()
            for line in lines[-40:]:
                sys.stdout.write(line)
            f.seek(0, os.SEEK_END)
            while True:
                line = f.readline()
                if line:
                    sys.stdout.write(line)
                    sys.stdout.flush()
                else:
                    time.sleep(0.4)
    except KeyboardInterrupt:
        print("\n（停止跟踪）")


def main():
    parser = argparse.ArgumentParser(
        prog="tv-dev.py",
        description="token-viewer 本地开发环境快速启停（跨平台）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=(
            "服务组：tv=[token-viewer]  web=[web]  all=全部\n"
            "缺省：up→tv，down/restart→all\n"
            "示例：\n"
            "  ./tv-dev.sh up              # 只起后端 :3003\n"
            "  ./tv-dev.sh up all          # 后端 + 前端热更新 :5174\n"
            "  ./tv-dev.sh status\n"
            "  ./tv-dev.sh logs token-viewer\n"
            "  ./tv-dev.sh build           # 仅构建前端 embed 产物\n"
            "  ./tv-dev.sh down\n"
        ),
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_up = sub.add_parser("up", help="启动（缺省 tv，仅 token-viewer）")
    p_up.add_argument("targets", nargs="*", help="组名(tv/web/all)或服务名，默认 tv")
    p_up.set_defaults(func=cmd_up)

    p_down = sub.add_parser("down", help="停止（缺省 all）")
    p_down.add_argument("targets", nargs="*")
    p_down.set_defaults(func=cmd_down)

    p_re = sub.add_parser("restart", help="重启（缺省 all）")
    p_re.add_argument("targets", nargs="*")
    p_re.set_defaults(func=cmd_restart)

    p_st = sub.add_parser("status", help="查看运行状态")
    p_st.set_defaults(func=cmd_status)

    p_log = sub.add_parser("logs", help="跟踪某服务日志")
    p_log.add_argument("service", help="服务名：token-viewer / web")
    p_log.set_defaults(func=cmd_logs)

    p_build = sub.add_parser("build", help="构建前端到 embed 目录")
    p_build.set_defaults(func=cmd_build)

    args = parser.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
