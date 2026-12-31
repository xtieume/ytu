"""Execute trusted project checks in profile order, or print their IDs with --plan."""
import argparse
from contextlib import contextmanager
from fnmatch import fnmatchcase
import hashlib
import json
import os
import signal
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import time

PROFILE = Path(".harness/profile.json")
COEXIST = Path(".harness/proveit")


OWN_KEYS = {"schema", "project", "branches", "gates", "ci_areas", "ci", "release", "guard", "evidence", "review",
            "entry_limits", "skill_lint", "dependencies", "automation", "completion", "ungated", "discovery_ignore"}


def native_profile(root, profile):
    """True when another harness owns this file. Ours needs a mark; a mistake in ours is still reported."""
    index = root / ".harness/index.json"
    if index.is_file() and b'"generated_sha256"' in index.read_bytes():
        return False                             # Installed earlier around a project-written profile.
    checks = profile.get("checks")
    if ("discovery" in profile or "packages" in profile
            or isinstance(checks, dict) and (not checks or any(
                isinstance(check, dict) and ("argv" in check or check.keys() <= {"cwd", "timeout"})
                for check in checks.values()))):
        return False
    gates, verification = profile.get("gates", {}), profile.get("verification")
    runners = verification.get("runners") if isinstance(verification, dict) else None
    runners = runners if isinstance(runners, dict) else {}
    if "checks" in profile or not isinstance(gates, dict) or any(
            not isinstance(names, list) or any(
                not isinstance(name, str) or " " in name and name not in runners for name in names)
            for names in gates.values()):
        return True                              # Commands or objects where ours names a check.
    # Other harnesses use this key too, so it settles nothing before the shapes above.
    return not isinstance(verification, dict) and bool(profile.keys() - OWN_KEYS)


OWN_INSTRUCTIONS = 20


def rich_instructions(root):
    """True before a first setup when the project already maintains many rules and skills of its own."""
    if any((root / ".harness" / name).exists() for name in ("index.json", "goalrun.json")):
        return False                             # Regular install that lost its profile. Keep reporting it.
    own = set()
    for host in (".claude", ".agents"):
        for kind, pattern in (("rules", "*.md"), ("skills", "*/SKILL.md")):
            folder = root / host / kind
            if folder.is_dir() and not folder.is_symlink() and not folder.parent.is_symlink():
                own.update((kind, path.stem if kind == "rules" else path.parent.name) for path in folder.glob(pattern)
                           if not path.is_symlink() and not path.parent.is_symlink())
    if len(own) < OWN_INSTRUCTIONS:
        return False
    # Names Proveit generates do not count: they may be left over from an earlier install.
    roles = runpy.run_path(str(Path(__file__).with_name("lifecycle.py")))["TEMPLATES"]
    return sum(name not in roles for _, name in own) >= OWN_INSTRUCTIONS


def profile_path_for(root):
    """Locate Proveit's profile. A native harness keeps .harness/profile.json to itself."""
    primary, coexist = root / PROFILE, root / COEXIST / "profile.json"
    for path in (primary, primary.parent, coexist, coexist.parent):
        if path.is_symlink():
            raise ValueError(f"refusing symlink: {path}")
    if coexist.with_name("index.json").is_file():
        return coexist
    if not primary.is_file():
        return coexist if rich_instructions(root) else primary
    profile = json.loads(primary.read_bytes())
    if not isinstance(profile, dict):
        raise ValueError("profile: expected object")
    if native_profile(root, profile):
        return coexist
    if not isinstance(profile.get("gates", {}), dict):
        raise ValueError("profile.gates: expected object")
    return primary


LEDGER = ".harness/gate-runs.json"


def check_def(profile, name):
    """A gate name's definition, checks first then verification.runners, so a test
    gate pointing at a runner is recorded and resolved like any other check."""
    found = profile.get("checks", {}).get(name)
    if not isinstance(found, dict):
        found = profile.get("verification", {}).get("runners", {}).get(name)
    return found if isinstance(found, dict) else None


def gate_signature(check):
    """Bind a recorded outcome to the exact command and directory it ran."""
    return hashlib.sha256(json.dumps([check.get("cwd", "."), check.get("argv", [])],
                                     sort_keys=True, ensure_ascii=False).encode()).hexdigest()


@contextmanager
def _ledger_lock(path):
    """Serialize ledger writers with an OS-level advisory lock on a file in the
    system temp dir, so the lock never dirties the checkout. The kernel drops the
    lock when the holder exits or is killed, so a crashed writer never wedges the
    ledger and no expiry, steal or lock-file removal is needed."""
    tag = hashlib.sha256(str(path.resolve()).encode()).hexdigest()[:16]
    lock = Path(tempfile.gettempdir()) / f"goalrun-gate-{tag}.lock"
    fd = os.open(str(lock), os.O_RDWR | os.O_CREAT, 0o600)
    try:
        if os.name == "nt":
            import msvcrt
            while True:
                try:
                    msvcrt.locking(fd, msvcrt.LK_LOCK, 1)
                    break
                except OSError:                 # LK_LOCK gives up after ~10s; keep waiting
                    continue
            try:
                yield
            finally:
                os.lseek(fd, 0, os.SEEK_SET)
                msvcrt.locking(fd, msvcrt.LK_UNLCK, 1)
        else:
            import fcntl
            fcntl.flock(fd, fcntl.LOCK_EX)
            try:
                yield
            finally:
                fcntl.flock(fd, fcntl.LOCK_UN)
    finally:
        os.close(fd)


def record_run(name, check, code, *, timed_out=False):
    """Append a real outcome to the local, gitignored run ledger. The whole
    read-modify-write runs under an OS lock, and the temp file is per-process, so
    concurrent gate runs never lose a record or collide on the temp name."""
    path = profile_path_for(Path.cwd()).parent / Path(LEDGER).name
    path.parent.mkdir(parents=True, exist_ok=True)
    with _ledger_lock(path):
        try:
            ledger = json.loads(path.read_bytes()) if path.exists() else {}
        except ValueError:
            ledger = {}
        if not isinstance(ledger, dict):
            ledger = {}
        entry = ledger.get(name)
        signature = gate_signature(check)
        # A changed command or directory invalidates the earlier record.
        if not isinstance(entry, dict) or entry.get("sig") != signature:
            entry = {"sig": signature}
        if not timed_out:
            entry["pass" if code == 0 else "fail"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        entry["last_exit"] = code
        ledger[name] = entry
        temporary = path.with_name(f"{path.name}.{os.getpid()}.tmp")
        temporary.write_bytes((json.dumps(ledger, indent=2, sort_keys=True) + "\n").encode())
        temporary.replace(path)


def strings(value, label):
    if not isinstance(value, list) or any(not isinstance(s, str) or not s.strip() for s in value):
        raise ValueError(f"{label} must be a string list")
    return value


def project_path(name):
    if not isinstance(name, str) or not name.strip() or Path(name).anchor:
        raise ValueError(f"invalid project path: {name}")
    path = Path(name).resolve(strict=True)
    path.relative_to(Path.cwd())
    return path


def affected(profile, changes):
    areas = profile.get("ci_areas", {})
    deps = profile.get("dependencies", {})
    for area, targets in deps.items():
        if area not in areas or set(strings(targets, area)) - areas.keys():
            raise ValueError(f"unknown area dependency: {area}")
    if not changes:
        return None
    selected = set()
    for path in changes:
        path = path.replace("\\", "/").removeprefix("./")
        matched = {area for area, patterns in areas.items()
                   if any(fnmatchcase(path, pat + ("*" if pat.endswith("/") else ""))
                          for pat in strings(patterns, area))}
        if not matched or "always" in matched:
            return None
        selected.update(matched)
    pending = list(selected)
    while pending:
        for area in deps.get(pending.pop(), []):
            if area not in selected:
                selected.add(area)
                pending.append(area)
    return selected


def delivery_sync(profile):
    enabled = profile.get("automation", {}).get("sync_before_delivery", False)
    if type(enabled) is not bool:
        raise ValueError("automation.sync_before_delivery must be boolean")
    if not enabled:
        return []
    tool = Path(__file__).with_name("harness.py")
    return [("harness-sync", [sys.executable, "-I", str(tool), "sync", "--check"], Path.cwd(), 120)]


def plan(profile, args):
    ui = profile.get("evidence", {}).get("ui", {})
    only_ui = args.stage == "push-selection" and ui.get("argv") and not profile["gates"][args.stage]
    commands = [] if only_ui else configured_plan(profile, args)
    if (ui.get("argv") or ui.get("screens")) and args.stage in ("test", "verify", "pre-push", "push-selection", "release-check"):
        tool = Path(__file__).with_name("ui_evidence.py")
        cmd = [sys.executable, "-I", str(tool)]
        commands[:0] = [("ui-capture", cmd, Path.cwd(), ui["timeout"] + 10),
                        ("ui-check", cmd + ["--check"], Path.cwd(), 30)]
    if args.stage in ("verify", "pre-push", "release-check"):
        commands = delivery_sync(profile) + commands
    return commands


def configured_plan(profile, args):
    if args.stage == "verify":
        adapter = project_path(profile["verification"]["adapter"])
        if not adapter.is_file() or args.extra:
            raise ValueError("verify requires a file adapter and no extra arguments")
        return [("verify", ["sh", adapter.as_posix()], Path.cwd(), None)]
    stage = profile.get("release", {}).get(args.stage, args.stage) if args.stage in ("version", "package") else args.stage
    ids = strings(profile["gates"][stage], stage)
    if not ids or len(set(ids)) != len(ids) or (args.extra and len(ids) != 1):
        raise ValueError("expected distinct checks and exactly one check for --args")
    selected = affected(profile, args.changed)
    commands = []
    for name in ids:
        check = check_def(profile, name)
        if not isinstance(check, dict):
            raise ValueError(f"unknown or invalid runner: {name}")
        cwd = project_path(check.get("cwd", "."))
        argv = strings(check["argv"], name)
        timeout = check.get("timeout", 300)
        areas = set(strings(check.get("areas", []), name))
        if areas - profile.get("ci_areas", {}).keys():
            raise ValueError(f"{name}: unknown check area")
        if not cwd.is_dir() or not argv or type(timeout) is not int or timeout <= 0:
            raise ValueError(f"{name}: invalid directory, command or timeout")
        if selected is None or not areas or "always" in areas or areas & selected:
            commands.append((name, argv + args.extra, cwd, timeout))
    if not commands:
        raise ValueError("no checks selected; retry without --changed")
    return commands


def run_check(argv, cwd, timeout, *, ui_producer=False, **kwargs):
    """Keep fixture servers in the check's process tree until timeout or interruption."""
    options = ({"creationflags": subprocess.CREATE_NEW_PROCESS_GROUP} if os.name == "nt"
               else {"start_new_session": True})
    with subprocess.Popen(argv, cwd=cwd, **options, **kwargs) as child:
        try:
            return child.wait(timeout=timeout)
        except (subprocess.TimeoutExpired, KeyboardInterrupt):
            try:
                if os.name == "nt":
                    subprocess.run(["taskkill.exe", "/PID", str(child.pid), "/T", "/F"],
                                   stdin=subprocess.DEVNULL, timeout=10)
                else:
                    # Supervisors may own other process groups. Give their
                    # cleanup handlers time to stop those children first.
                    os.killpg(child.pid, signal.SIGINT)
                    try:
                        child.wait(timeout=1 if ui_producer else 3)
                    except subprocess.TimeoutExpired:
                        pass
                    os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass  # The group exited between the timed wait and the kill.
            finally:
                child.kill()
            raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("stage")
    parser.add_argument("--changed", nargs="+")
    parser.add_argument("--plan", action="store_true")
    parser.add_argument("--args", dest="extra", nargs=argparse.REMAINDER, default=[])
    args = parser.parse_args()
    try:
        profile = json.loads(profile_path_for(Path.cwd()).read_bytes())
        commands = plan(profile, args)
        if args.plan:
            print(json.dumps([name for name, *_ in commands]))
            return 0
        for name, argv, cwd, timeout in commands:
            print(f"running {name}", file=sys.stderr)
            timed_out = False
            try:
                code = run_check(argv, cwd, timeout)
            except subprocess.TimeoutExpired:
                print(f"{name} exceeded {timeout}s", file=sys.stderr)
                code = 124
                timed_out = True
            # Record only when the command that just ran is the check's own definition,
            # matched by argv and directory: a synthetic step (verify, ui-*, delivery
            # sync) sharing a check's name must not have its outcome recorded for it.
            definition = check_def(profile, name)
            if not args.extra and isinstance(definition, dict) and list(definition.get("argv", [])) == list(argv):
                try:
                    same_cwd = project_path(definition.get("cwd", ".")) == cwd
                except (OSError, ValueError):
                    same_cwd = False
                if same_cwd:
                    record_run(name, definition, code, timed_out=timed_out)
            if code:
                return code if code > 0 else 128 - code
        return 0
    except (OSError, ValueError, KeyError, AttributeError, TypeError, OverflowError) as exc:
        print(f"cannot run {args.stage}: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
