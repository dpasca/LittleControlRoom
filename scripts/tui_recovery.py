"""Opt-in local safety net for the first ordinary make tui after an upgrade.

No daemon or automatic quit. Run the normal Go command on the caller's tty.
If startup fails, run the prebuilt previous version on the latest database.
"""
import contextlib
import fcntl
import hashlib
import http.client
import json
import os
from pathlib import Path
import shutil
import signal
import sqlite3
import subprocess
import sys
import termios
import time

ROOT = Path(__file__).resolve().parents[1]
KIT = ROOT / "dist/tui-recovery"
PLAN = KIT / "profile.json"
RESCUE = KIT / "previous"


def lease(db):
    try:
        with Path(str(db) + ".runtime.lock").open("rb") as f:
            try:
                fcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return json.load(f)
    except FileNotFoundError:
        pass
    return None


def get(port, endpoint):
    h = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
    try:
        h.request("GET", endpoint, headers={"X-LCR-Board": "1"})
        response = h.getresponse()
        if response.status != 200:
            raise OSError(endpoint)
        return json.load(response)
    finally:
        h.close()


def snapshot(db, config):
    dst = KIT / "before.sqlite"
    tmp = KIT / "snapshot.tmp"
    if shutil.disk_usage(KIT).free < 3 * db.stat().st_size:
        raise OSError("insufficient backup space")
    shutil.copyfile(config, KIT / "before.toml")
    with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=rw", uri=True)) as src:
        src.execute("pragma query_only=ON")
        with contextlib.closing(sqlite3.connect(tmp)) as copy:
            src.backup(copy)
            if copy.execute("pragma quick_check").fetchone() != ("ok",):
                raise OSError("backup integrity check failed")
            pending = [row[0] for row in copy.execute(
                "select id from control_operations where status='waiting_for_confirmation'")]
            copy.execute("pragma journal_mode=delete")
    tmp.replace(dst)
    return pending


def reconcile(db, pending, port):
    # The startup relay briefly moves waiting operations back to proposed.
    end = time.monotonic() + 12
    while True:
        rows = get(port, "/api/owner-cards?inbox=1")["controls"] or []
        visible = [item["id"] for item in rows]
        with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)) as conn:
            after = [row[0] for row in conn.execute(
                "select id from control_operations where status='waiting_for_confirmation'")]
            blocks = list(conn.execute("select substr(request,9),id from human_blocks where resolved=0 and substr(request,1,8)='control:'"))
        missing = []
        for op in pending:
            ids = [block for key, block in blocks if key == op]
            if op not in after or len(ids) != 1 or visible.count(ids[0]) != 1:
                missing.append(op)
        if not missing or time.monotonic() >= end:
            return dict(before=pending, after=after, unverified=missing)
        time.sleep(.5)


def main():
    args = sys.argv[1:]
    normal = ["go", "run", "./cmd/lcroom", "tui", *args]
    db = Path(args[args.index("--db") + 1]).resolve()
    cfg = Path(args[args.index("--config") + 1]).resolve()
    plan = json.loads(PLAN.read_text())
    if (str(db), str(cfg), str(ROOT)) != (plan["db"], plan["config"], plan["root"]) or not sys.stdin.isatty():
        os.execvp("go", normal)
    if KIT.is_symlink() or KIT.stat().st_uid != os.getuid() or KIT.stat().st_mode & 0o077:
        raise PermissionError("unsafe recovery directory")
    if RESCUE.is_symlink() or hashlib.sha256(RESCUE.read_bytes()).hexdigest() != plan["sha256"]:
        raise PermissionError("previous binary changed")
    lock = (KIT / "startup.lock").open("a")
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    if lease(db):
        raise RuntimeError("LCR is already running")
    if any(start <= time.time() < end for start, end in plan.get("defer", [])):
        print("Using previous version during the scheduled release window.", file=sys.stderr)
        os.execv(RESCUE, [str(RESCUE), "tui", *args])
    tty = termios.tcgetattr(0)
    port = plan["port"]
    # A settings change may move or disable the HTTP listener. Never stop
    # a running TUI on the strength of a probe against an obsolete port.
    verified_config = plan.get("config_sha256")

    def fallback(reason):
        if lease(db):
            raise RuntimeError("another runtime owns this database")
        print("Startup failed. Using the previous version.", reason, file=sys.stderr, flush=True)
        termios.tcsetattr(0, termios.TCSANOW, tty)
        os.execv(RESCUE, [str(RESCUE), "tui", *args])

    print("Backing up LCR before startup…", file=sys.stderr, flush=True)
    try:
        with_config = hashlib.sha256(cfg.read_bytes()).hexdigest() == verified_config
        pending = snapshot(db, cfg)
        child = subprocess.Popen(normal)
    except (OSError, sqlite3.Error) as err:
        fallback(err)
    deadline = None
    pid = None
    while child.poll() is None:
        time.sleep(.2)
        try:
            who = lease(db)
            if who:
                if who["db_path"] != str(db) or who["cwd"] != str(ROOT) or who["args"][1:] != normal[3:]:
                    return child.wait()
                if pid is None:
                    pid = who["pid"]
                    deadline = time.monotonic() + 25
                if pid != who["pid"]:
                    return child.wait()
                health = get(port, "/health")
                if health.get("status") == "ok" and health.get("config_path") == str(cfg):
                    inbox = get(port, "/api/owner-cards?inbox=1")
                    if "controls" in inbox and "cards" in inbox:
                        break
        except (OSError, ValueError, http.client.HTTPException):
            pass
        if deadline is not None and time.monotonic() > deadline:
            # Never signal a different runtime or kill an existing user session.
            owner = lease(db)
            if not owner or owner["pid"] != pid or child.poll() is not None:
                return child.wait()
            if not with_config or hashlib.sha256(cfg.read_bytes()).hexdigest() != verified_config:
                return child.wait()
            parent = subprocess.check_output(["/bin/ps", "-p", str(pid), "-o", "ppid="], text=True)
            if int(parent) != child.pid or lease(db) != owner:
                return child.wait()
            os.kill(pid, signal.SIGTERM)
            try:
                child.wait(timeout=15)
            except subprocess.TimeoutExpired:
                return child.wait()
            fallback("startup timed out")
    else:
        if child.returncode <= 0:
            return child.returncode
        fallback("exit %s" % child.returncode)

    # Healthy host owns the terminal. A reconciliation failure must not
    # terminate it or replay a request. Keep the receipt for the director.
    try:
        report = reconcile(db, pending, port)
        report.update(pid=pid, started_at=who["started_at"])
        (KIT / "result.json").write_text(json.dumps(report))
        if not report["unverified"] and child.poll() is None and lease(db) == who:
            PLAN.rename(KIT / "started.json")
    except Exception as err:
        print("Check LCR startup receipt:", err, file=sys.stderr)
    return child.wait()


if __name__ == "__main__":
    sys.exit(main())
