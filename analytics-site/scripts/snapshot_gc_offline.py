#!/usr/bin/env python3
"""Offline, fail-closed analytics-site snapshot reclamation (Linux, stdlib only)."""
import argparse
import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import stat
import sys
import time

ID = re.compile(r"mirror-[0-9]{19}\Z")
SHA = re.compile(r"[a-f0-9]{64}\Z")
KEEP = 8
GRACE = 30 * 60
RULE = "mirror-test-v1"
KINDS = {"common", "login", "drawing", "task", "rank-state", "overview-state"}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def exists(path):
    return os.path.lexists(path)


def regular(path):
    st = path.lstat()
    require(stat.S_ISREG(st.st_mode), f"not a regular file: {path}")
    require(path.resolve(strict=True) == path, f"symlinked path: {path}")
    return st


def directory(path):
    st = path.lstat()
    require(stat.S_ISDIR(st.st_mode) and path.resolve(strict=True) == path,
            f"not a real directory: {path}")
    return st


def json_file(path):
    regular(path)
    with path.open("r", encoding="utf-8") as f:
        return json.load(f)


@contextlib.contextmanager
def locked(root):
    # Use exactly the existing Linux flock used by Go lockRoot. Never create,
    # replace, or remove WRITER.lock; missing lock means the root is unverified.
    path = root / "WRITER.lock"
    before = regular(path)
    fd = os.open(path, os.O_RDWR | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        st = os.fstat(fd)
        require((st.st_dev, st.st_ino) == (before.st_dev, before.st_ino),
                "writer lock changed")
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield
    finally:
        os.close(fd)


def validate_root(root, control):
    directory(root)
    directory(control)
    require(root == control or control in root.parents,
            "control root must contain data root")
    require(not {".restore-staging", ".restore-previous"} & set(root.parts),
            "refusing restore staging/archive root")
    regular(root / "MODE")
    require((root / "MODE").read_text().strip() == "mirror", "not a mirror root")
    regular(root / "SOURCE_IDENTITY")
    require(SHA.fullmatch((root / "SOURCE_IDENTITY").read_text().strip()),
            "invalid mirror source identity")
    for base in {root, control}:
        for marker in ("PROMOTE_DATA_ROOT.json", "RESTORE_PENDING", "BOOTSTRAP_INCOMPLETE"):
            require(not exists(base / marker), f"maintenance marker present: {marker}")
        activation = base / "ACTIVE_DATA_ROOT.json"
        if exists(activation):
            a = json_file(activation)
            require(a.get("version") == 1 and not a.get("expected_snapshot")
                    and a.get("fixed_root") is True
                    and a.get("active") == str(root.relative_to(base)),
                    "restore activation pending, legacy, or not this root")
    regular(root / "CURRENT")


def read_current(root):
    current = (root / "CURRENT").read_text().strip()
    require(ID.fullmatch(current), "invalid CURRENT")
    return current


def load_manifest(root, sid, verified):
    m = json_file(root / "manifests" / (sid + ".json"))
    require(m.get("ID") == sid and m.get("SchemaVersion") == 1
            and m.get("RuleVersion") == RULE and m.get("Timezone") == "Asia/Shanghai"
            and type(m.get("sequence")) is int
            and m["sequence"] == int(sid[7:])
            and type(m.get("generated_at")) is int and m["generated_at"] > 0
            and isinstance(m.get("progress"), dict), f"invalid manifest: {sid}")
    parent = m.get("Parent", "")
    require(isinstance(parent, str) and (not parent or
            (ID.fullmatch(parent) and parent < sid)), f"invalid parent: {sid}")
    require(isinstance(m.get("Files"), list) and m["Files"], f"empty manifest: {sid}")
    paths = set()
    for f in m["Files"]:
        rel = f.get("Path")
        require(isinstance(rel, str), "invalid manifest path")
        p = PurePosixPath(rel)
        require(str(p) == rel and not p.is_absolute() and ".." not in p.parts
                and len(p.parts) >= 3 and p.parts[0] == "immutable"
                and p.suffix == ".parquet"
                and SHA.fullmatch(str(f.get("SHA256", "")))
                and type(f.get("Rows")) is int and f["Rows"] >= 0
                and rel not in paths, f"invalid manifest entry in {sid}")
        signature = (f["SHA256"], f["Rows"])
        if rel in verified:
            require(verified[rel] == signature, f"conflicting immutable entry: {rel}")
        else:
            regular(root / rel)
            verified[rel] = signature
        paths.add(rel)
    return m, paths


def recent(st, cutoff):
    return max(st.st_mtime, st.st_ctime) >= cutoff


def file_fingerprint(st):
    return [st.st_dev, st.st_ino, st.st_size, st.st_blocks,
            st.st_nlink, st.st_mtime_ns, st.st_ctime_ns]


def recognized_parquet(rel):
    p = PurePosixPath(rel)
    return (len(p.parts) == 5 and p.parts[0] == "immutable"
            and ID.fullmatch(p.parts[1]) and p.parts[2] in KINDS
            and re.fullmatch(r"\d{4}-\d{2}-\d{2}", p.parts[3])
            and p.suffix == ".parquet")


def plan(root, now=None):
    cutoff = (time.time() if now is None else now) - GRACE
    current = read_current(root)
    manifests = root / "manifests"
    immutable = root / "immutable"
    dev = directory(root).st_dev
    # st_dev alone cannot detect a bind mount of the same filesystem. Refuse
    # all mounts inside the two owned subtrees, including same-device binds.
    with open("/proc/self/mountinfo", encoding="utf-8") as mounts:
        for line in mounts:
            raw = line.split()[4]
            mount = Path(re.sub(r"\\([0-7]{3})", lambda m: chr(int(m[1], 8)), raw))
            require(not any(mount == d or d in mount.parents for d in (manifests, immutable)),
                    f"nested snapshot mount: {mount}")
    require(directory(manifests).st_dev == dev and directory(immutable).st_dev == dev,
            "nested mount in snapshot store")
    entries = {}
    for p in manifests.iterdir():
        st = regular(p)
        require(st.st_dev == dev, "nested mount in manifests")
        if p.name.startswith(".candidate-"):
            # Unknown/temporary manifest files are not reclaimed by this tool.
            continue
        require(p.suffix == ".json" and ID.fullmatch(p.stem),
                f"unknown manifest entry: {p.name}")
        entries[p.stem] = st
    require(current in entries, "CURRENT manifest missing")

    # Retain the same committed ancestry available on process restart, plus
    # every recent manifest, including unpublished ones. Older missing parent
    # is allowed (a restored archive intentionally contains one manifest).
    retained = {sid for sid, st in entries.items()
                if recent(st, cutoff) or int(sid[7:]) / 1e9 >= cutoff}
    refs = set()
    active_refs = set()
    loaded = set()
    verified = {}
    sid = current
    for _ in range(KEEP):
        if not sid or sid not in entries:
            break
        m, paths = load_manifest(root, sid, verified)
        if sid == current:
            active_refs = paths
            # Bulk progress is committed with CURRENT; do not reclaim during
            # incomplete imports in the emergency tool.
            require(not m.get("bulk_checkpoint"), "bulk checkpoint present; refuse GC")
        refs.update(paths)
        retained.add(sid)
        loaded.add(sid)
        sid = m.get("Parent", "")
    for sid in sorted(retained - loaded):
        _, paths = load_manifest(root, sid, verified)
        refs.update(paths)

    stale_manifests = {f"manifests/{sid}.json": file_fingerprint(st)
                       for sid, st in entries.items() if sid not in retained}
    stale_files = {}
    groups = {}

    def account(st, candidate):
        k = (st.st_dev, st.st_ino)
        g = groups.setdefault(k, [st.st_blocks * 512, st.st_nlink, 0, 0])
        require(g[:2] == [st.st_blocks * 512, st.st_nlink], "inode changed during scan")
        g[2] += 1
        g[3] += int(candidate)

    for sid, st in entries.items():
        account(st, sid not in retained)

    def walk_error(error):
        raise error

    for base, dirs, files in os.walk(immutable, topdown=True, followlinks=False, onerror=walk_error):
        base = Path(base)
        for name in dirs:
            p = base / name
            require(directory(p).st_dev == dev, f"nested mount: {p}")
        for name in files:
            p = base / name
            st = regular(p)
            require(st.st_dev == dev, f"nested mount: {p}")
            rel = p.relative_to(root).as_posix()
            candidate = (rel not in refs and recognized_parquet(rel)
                         and not recent(st, cutoff)
                         and int(PurePosixPath(rel).parts[1][7:]) / 1e9 < cutoff)
            if candidate:
                stale_files[rel] = file_fingerprint(st)
            account(st, candidate)

    # st_blocks reports allocated 512-byte blocks. An inode only releases its
    # data when all its links are removed; links outside the scan are excluded.
    reclaim = sum(g[0] for g in groups.values() if g[1] == g[2] == g[3])
    payload = {"current": current, "retained": sorted(retained),
               "manifests": stale_manifests, "parquet": stale_files}
    token = hashlib.sha256(json.dumps(payload, sort_keys=True,
                                      separators=(",", ":")).encode()).hexdigest()
    report = {"current": current, "retained_manifests": len(retained),
              "active_file_count": len(active_refs), "protected_file_count": len(refs),
              "expired_manifests": len(stale_manifests),
              "unreferenced_parquet": len(stale_files),
              "estimated_reclaim_allocated_bytes": reclaim, "plan_sha256": token}
    return report, payload


def fsync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def execute(root, report, payload, expected, token):
    require(report["current"] == expected and report["plan_sha256"] == token,
            "plan changed; run dry-run again")
    require(read_current(root) == expected, "CURRENT changed")
    # Recheck every candidate before making *any* deletion. Hardlinks may
    # change ctime/nlink when an earlier link is unlinked, so do this up front.
    for rel, fp in {**payload["manifests"], **payload["parquet"]}.items():
        require(file_fingerprint(regular(root / rel)) == fp, f"candidate changed: {rel}")
    # Delete expired manifests first. A crash can leave extra unreferenced
    # Parquet, but must not leave a retained manifest referencing deleted data.
    for rel in payload["manifests"]:
        (root / rel).unlink()
    fsync_dir(root / "manifests")
    touched = set()
    for rel in payload["parquet"]:
        p = root / rel
        p.unlink()
        touched.add(p.parent)
    for p in touched:
        fsync_dir(p)
    # Only remove known, empty snapshot subdirectories that are ancestors
    # of files actually deleted. Never recursively delete a snapshot root.
    affected = {parent for d in touched for parent in (d, *d.parents)
                if parent != root / "immutable" and root / "immutable" in parent.parents}
    for p in sorted(affected, key=lambda x: len(x.parts), reverse=True):
        try:
            p.rmdir()
        except OSError:
            pass
    require(read_current(root) == expected, "CURRENT changed unexpectedly")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", required=True, type=Path,
                        help="actual host-mounted fixed analytics data root")
    parser.add_argument("--control-root", type=Path,
                        help="explicit stable control root if different")
    parser.add_argument("--apply", action="store_true",
                        help="delete only the exact approved dry-run plan")
    parser.add_argument("--expected-current")
    parser.add_argument("--plan-sha256")
    args = parser.parse_args(argv)
    try:
        root = args.root.absolute()
        control = (args.control_root or root).absolute()
        directory(root)
        directory(control)
        with contextlib.ExitStack() as stack:
            stack.enter_context(locked(control))
            if root != control:
                stack.enter_context(locked(root))
            validate_root(root, control)
            report, payload = plan(root)
            print(json.dumps(report, ensure_ascii=False, indent=2), flush=True)
            if args.apply:
                require(args.expected_current and args.plan_sha256,
                        "--apply requires --expected-current and --plan-sha256")
                execute(root, report, payload, args.expected_current, args.plan_sha256)
                print("GC_COMPLETE", flush=True)
    except (OSError, ValueError, TypeError, KeyError, AttributeError) as e:
        print(f"GC_REFUSED_OR_INTERRUPTED: {e}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
