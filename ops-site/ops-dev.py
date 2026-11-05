#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""ops-dev.py — ops-site / 主站 本地开发环境快速启停（跨平台：macOS / Linux / Windows）。

替代旧 ops-dev.sh。纯 Python3 + psutil，Windows 同事可直接运行。

服务：
  ops-site       go run ./cmd/ops-site serve   （端口 OPS_SITE_PORT，默认 3002）
  main-backend   go run main.go                （主站后端，端口 3000）
  main-frontend  bun run dev   @ web          （主站前端 rsbuild，端口 5173，proxy /api->3000）

服务组：
  ops    = [ops-site]
  main   = [main-backend, main-frontend]
  all    = ops + main

用法：
  python ops-dev.py up ops          只启动 ops-site
  python ops-dev.py up main         启动主站前端 + 后端
  python ops-dev.py up              缺省只启 ops-site（= ops）
  python ops-dev.py up all          启动全部（ops + main）
  python ops-dev.py down [组/服务]   停止（缺省 ops）
  python ops-dev.py restart [组/服务]
  python ops-dev.py status          查看运行状态 + HTTP 探测
  python ops-dev.py logs <服务>      跟踪日志（tail -f 等价）

运行期文件（PID/日志）落在 ops-site/.ops-dev/，已加入 .gitignore。
"""
import argparse
import os
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path
from urllib.request import urlopen
from urllib.error import URLError

try:
    import psutil
except ImportError:
    sys.exit(
        "缺少依赖 psutil。请先安装：\n"
        "  pip install psutil\n"
        "（用于跨平台进程树管理与端口清理）"
    )

# ---------------------------------------------------------------------------
# 路径与服务定义
# ---------------------------------------------------------------------------
SCRIPT_DIR = Path(__file__).resolve().parent          # ops-site/
REPO_ROOT = SCRIPT_DIR.parent                          # 仓库根（主站）
RUNTIME_DIR = SCRIPT_DIR / ".ops-dev"                  # PID + 日志


def _ops_site_port() -> int:
    """从 ops-site/.env 读 OPS_SITE_PORT，缺省 3002。"""
    env = SCRIPT_DIR / ".env"
    if env.exists():
        for line in env.read_text(encoding="utf-8", errors="ignore").splitlines():
            line = line.strip()
            if line.startswith("OPS_SITE_PORT="):
                val = line.split("=", 1)[1].strip()
                if val.isdigit():
                    return int(val)
    return 3002


# 每个服务：cmd（列表，跨平台 shell=False）、cwd、port、健康探测路径
def _services() -> dict:
    return {
        "ops-site": {
            "cmd": ["go", "run", "./cmd/ops-site", "serve"],
            "cwd": SCRIPT_DIR,
            "port": _ops_site_port(),
            "probe": "/login",
        },
        "main-backend": {
            "cmd": ["go", "run", "main.go"],
            "cwd": REPO_ROOT,
            "port": 3000,
            "probe": "/api/status",
        },
        "main-frontend": {
            "cmd": ["bun", "run", "dev"],
            # 上游合流后前端统一到单树 web/（web/classic 与 web/default 都已删除），
            # 这里曾指向 web/classic —— 目录不存在，`up main` 直接起不来。
            "cwd": REPO_ROOT / "web",
            "port": 5173,
            "probe": "/",
        },
    }


GROUPS = {
    "ops": ["ops-site"],
    "main": ["main-backend", "main-frontend"],
    "all": ["ops-site", "main-backend", "main-frontend"],
}


def _pid_file(name: str) -> Path:
    return RUNTIME_DIR / f"{name}.pid"


def _log_file(name: str) -> Path:
    return RUNTIME_DIR / f"{name}.log"


# ---------------------------------------------------------------------------
# 进程辅助（跨平台）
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
    return pid is not None and psutil.pid_exists(pid) and \
        psutil.Process(pid).status() != psutil.STATUS_ZOMBIE


def _kill_tree(pid: int, timeout: float = 8.0):
    """优雅终止整棵进程树（go run / bun 都会派生子进程，必须连子进程一起杀）。"""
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
    for p in alive:  # 还没退就强杀
        try:
            p.kill()
        except psutil.NoSuchProcess:
            pass


def _port_listeners(port: int):
    """返回监听指定端口的进程 PID 列表。

    优先用 psutil 遍历（跨平台、无外部依赖）；但 macOS/Windows 上非 root
    通常看不到他人进程的连接，故回退到系统命令（lsof / netstat）兜底，
    确保能清理上次会话残留的服务进程。
    """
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


def _port_listeners_syscmd(port: int):
    """系统命令回退：lsof（mac/linux）或 netstat（windows）。"""
    pids = set()
    try:
        if os.name == "nt":
            out = subprocess.run(
                ["netstat", "-ano", "-p", "TCP"],
                capture_output=True, text=True, timeout=5,
            ).stdout
            for line in out.splitlines():
                parts = line.split()
                # 形如: TCP  0.0.0.0:5173  0.0.0.0:0  LISTENING  1234
                if len(parts) >= 5 and parts[3] == "LISTENING" \
                        and parts[1].endswith(f":{port}"):
                    if parts[-1].isdigit():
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
        pass  # 命令不存在则放弃回退，psutil 结果已尽力
    return pids


def _free_port(port: int):
    """清理占用端口的残留进程（上次没干净退出时）。"""
    for pid in _port_listeners(port):
        print(f"  端口 {port} 被 pid={pid} 占用，清理…")
        _kill_tree(pid, timeout=4.0)


def _http_code(port: int, path: str, timeout: float = 1.5):
    try:
        with urlopen(f"http://127.0.0.1:{port}{path}", timeout=timeout) as r:
            return r.getcode()
    except URLError as e:
        code = getattr(getattr(e, "reason", None), "errno", None)
        return f"err({e.reason})" if code is None else f"err({code})"
    except Exception as e:  # noqa: BLE001
        return f"err({type(e).__name__})"


def _port_open(port: int) -> bool:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(0.4)
        return s.connect_ex(("127.0.0.1", port)) == 0


# ---------------------------------------------------------------------------
# 命令实现
# ---------------------------------------------------------------------------
def _resolve_targets(tokens):
    """把组名/服务名解析为去重且有序的服务列表。"""
    svcs = _services()
    if not tokens:
        tokens = ["ops"]  # 缺省只启 ops-site；显式 `up main`/`up all` 才带起主站前后端
    ordered = []
    for tok in tokens:
        if tok in GROUPS:
            names = GROUPS[tok]
        elif tok in svcs:
            names = [tok]
        else:
            sys.exit(f"未知目标 '{tok}'。可选组：{', '.join(GROUPS)}；"
                     f"服务：{', '.join(svcs)}")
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
    _free_port(svc["port"])
    RUNTIME_DIR.mkdir(exist_ok=True)
    log = _log_file(name)
    print(f"[{name}] 启动：{' '.join(svc['cmd'])}  (cwd={cwd}, port={svc['port']})")
    # 跨平台后台启动：新进程组，便于整树终止
    kwargs = {}
    if os.name == "nt":
        kwargs["creationflags"] = subprocess.CREATE_NEW_PROCESS_GROUP
    else:
        kwargs["start_new_session"] = True
    with open(log, "ab") as lf:
        lf.write(f"\n===== {time.strftime('%Y-%m-%d %H:%M:%S')} start =====\n".encode())
        lf.flush()
        proc = subprocess.Popen(
            svc["cmd"], cwd=str(cwd),
            stdout=lf, stderr=subprocess.STDOUT,
            stdin=subprocess.DEVNULL, **kwargs,
        )
    _pid_file(name).write_text(str(proc.pid))
    print(f"[{name}] pid={proc.pid}  日志：{log}")


def _wait_health(names, settle=2.0):
    """启动后给一点时间，做一次端口/HTTP 探测汇总。"""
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
            print(f"  [{name}] OK  pid={pid}  http://localhost:{port}{probe} "
                  f"-> {_http_code(port, probe)}")
        else:
            print(f"  [{name}] pid={pid} 运行中，端口 {port} 尚未就绪"
                  f"（首次 go run/bun 编译较慢，稍后用 status 复查）")


def cmd_up(args):
    names = _resolve_targets(args.targets)
    print(f"启动目标：{', '.join(names)}\n")
    for name in names:
        _start_one(name)
    _wait_health(names)


def cmd_down(args):
    names = _resolve_targets(args.targets)
    print(f"停止目标：{', '.join(names)}")
    for name in names:
        pid = _read_pid(name)
        if _alive(pid):
            print(f"[{name}] 停止 (pid={pid})…")
            _kill_tree(pid)
            print(f"[{name}] 已停止")
        else:
            # 进程没了但端口可能仍被残留占用，兜底清理
            port = _services()[name]["port"]
            if _port_listeners(port):
                print(f"[{name}] PID 失效，但端口 {port} 仍占用，清理…")
                _free_port(port)
            else:
                print(f"[{name}] 未在运行")
        _pid_file(name).unlink(missing_ok=True)


def cmd_restart(args):
    cmd_down(args)
    time.sleep(1.0)
    cmd_up(args)


def cmd_status(args):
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
            # 端口被非本脚本启动的进程占用（如手动起的、上次残留）
            ext = _port_listeners(port)
            ext_s = ext[0] if ext else "?"
            print(f"{name:<16}{'外部占用':<7}{str(ext_s):<10}{str(port):<8}"
                  f"非本脚本托管（down 可清理）")
        else:
            print(f"{name:<16}{'已停止':<8}{'-':<10}{str(port):<8}-")


def cmd_logs(args):
    name = args.service
    if name not in _services():
        sys.exit(f"未知服务 '{name}'。可选：{', '.join(_services())}")
    log = _log_file(name)
    if not log.exists():
        sys.exit(f"日志不存在：{log}（该服务可能还没启动过）")
    # 跨平台 tail -f：自实现轮询
    print(f"== 跟踪 {log}（Ctrl-C 退出）==")
    try:
        with open(log, "r", encoding="utf-8", errors="ignore") as f:
            # 先打印末尾 ~40 行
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
        prog="ops-dev.py",
        description="ops-site / 主站 本地开发环境快速启停（跨平台）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="服务组：ops=[ops-site]  main=[main-backend, main-frontend]  all=全部\n"
               "缺省目标：ops（仅 ops-site）；显式 up all 才带起主站前后端\n"
               "示例：python ops-dev.py up | up main | up all | down | status | logs ops-site",
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_up = sub.add_parser("up", help="启动（缺省 ops，仅 ops-site）")
    p_up.add_argument("targets", nargs="*", help="组名(ops/main/all)或服务名，默认 ops")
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
    p_log.add_argument("service", help="服务名：ops-site / main-backend / main-frontend")
    p_log.set_defaults(func=cmd_logs)

    args = parser.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
