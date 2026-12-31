"""Capture fresh UI evidence and verify it against HEAD and optional approved PNGs."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import runpy

profile_path_for = runpy.run_path(str(Path(__file__).with_name("gates.py")))["profile_path_for"]


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def snapshot():
    if git("status", "--porcelain", "--untracked-files=normal"):
        raise ValueError("UI evidence requires a clean checkout")
    return git("rev-parse", "HEAD")


def images(folder, screens):
    result = {}
    for name in screens:
        if not re.fullmatch(r"[A-Za-z0-9_-]+[.]png", name):
            raise ValueError("invalid screenshot filename")
        path = folder / name
        if path.is_symlink() or not path.is_file():
            raise ValueError(f"missing or linked image: {name}")
        data = path.read_bytes()
        if not data.startswith(b"\x89PNG\r\n\x1a\n") or not data.endswith(b"IEND\xaeB`\x82"):
            raise ValueError(f"invalid PNG: {name}")
        result[name] = hashlib.sha256(data).hexdigest()
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    ui = json.loads(profile_path_for(Path.cwd()).read_bytes())["evidence"]["ui"]
    names = ui["screens"]
    if not names or len(set(names)) != len(names) or not ui["argv"] or ui["timeout"] <= 0:
        raise ValueError("configure distinct screens, producer argv and positive timeout")
    head = snapshot()
    root = Path(git("rev-parse", "--git-path", "ui-evidence")).resolve()
    root.mkdir(parents=True, exist_ok=True)
    pointer = root / "current.json"
    if args.check:
        record = json.loads(pointer.read_bytes())
        if record["commit"] != head:
            raise ValueError("stale UI evidence")
        folder = (root / record["folder"]).resolve(strict=True)
        if folder.parent != root:
            raise ValueError("invalid evidence directory")
    else:
        pointer.unlink(missing_ok=True)
        folder = Path(tempfile.mkdtemp(prefix=head[:12]+"-", dir=root))
        run_check = runpy.run_path(str(Path(__file__).with_name("gates.py")))["run_check"]
        code = run_check([*ui["argv"], str(folder)], Path.cwd(), ui["timeout"], ui_producer=True)
        if code:
            raise ValueError(f"producer exited {code}")
    hashes = images(folder, names)
    if ui["baseline_dir"]:
        baseline = Path(ui["baseline_dir"]).resolve(strict=True)
        baseline.relative_to(Path.cwd())
        if images(baseline, names) != hashes:
            raise ValueError(f"visual baseline mismatch: {folder}")
    expected = {"commit": head, "folder": folder.name, "sha256": hashes}
    if snapshot() != head or (args.check and record != expected):
        raise ValueError("changed UI evidence or checkout")
    if not args.check:
        pointer.write_text(json.dumps(expected, indent=2)+"\n")
    print(pointer, head, *names)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, OSError, subprocess.SubprocessError) as exc:
        sys.exit(f"UI evidence failed: {exc}")
