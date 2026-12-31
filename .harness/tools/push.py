"""Read Git pre-push updates, verify HEAD feature coverage and run selected checks."""
import argparse
import os
import json
from pathlib import Path
import re
import subprocess
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from gates import delivery_sync, plan, profile_path_for, run_check, strings
from description import covers


def git(*args):
    return subprocess.check_output(["git", *args], stdin=subprocess.DEVNULL).decode("utf8")


def clean(sha):
    if sha != git("rev-parse", "HEAD").strip() or git("status", "--porcelain", "--untracked-files=all"):
        raise ValueError("push must match clean HEAD")


def requirements(profile, remote, new_remote):
    branch = profile["branches"]["base"]
    # Git passes a URL/path instead of a name for direct pushes. Only
    # reuse a tracking branch if the configured push URL matches uniquely.
    names = git("remote").splitlines()
    target = remote
    if remote not in names:
        matches = [name for name in names if remote in
                   git("remote", "get-url", "--push", "--all", "--", name).splitlines()]
        if len(matches) == 1:
            target = matches[0]
        elif len(matches) > 1:
            raise ValueError("ambiguous destination; push using a named remote")
    ref = f"refs/remotes/{target}/{branch}"
    if ref not in git("for-each-ref", "--format=%(refname)", ref).splitlines():
        if new_remote and not git("for-each-ref", "refs/remotes") and not git("ls-remote", "--refs", "--", remote):
            return []
        raise ValueError("fetch the destination base branch before pushing")
    base = git("merge-base", ref, "HEAD").strip()
    files = git("diff", "--no-renames", "--name-only", "-z", base, "HEAD", "--").split("\0")[:-1]
    trailers = git("show", "-s", "--format=%(trailers:key=Feature,valueonly)", "HEAD").splitlines()
    checks, paths, seen = [], [], set()
    for value in trailers:
        if not value:
            continue
        match = re.fullmatch(r"(F-\d{4}) r([1-9]\d*)", value)
        if not match or match[1] in seen:
            raise ValueError(f"invalid or duplicate feature: {value}")
        key = match[1]
        seen.add(key)
        record = json.loads(Path(f".harness/features/{key}/feature.json").read_bytes())
        if record["id"] != key or record["revision"] != int(match[2]):
            raise ValueError(f"wrong feature revision: {value}")
        paths.extend(strings(record["allowed_paths"], key))
        checks.extend(strings(record["required_checks"], key))
    if not seen:
        raise ValueError("commit trailer required, e.g. Feature: F-0001 r3")
    missing = [name for name in files if not any(covers(name, pat) for pat in paths)]
    if missing:
        raise ValueError(f"outside declared feature scope: {missing}")
    return checks


def main(remote, *, delivery=False):
    path = profile_path_for(Path.cwd())
    coexist = path.parent.name == "proveit"
    profile = json.loads(path.read_bytes())
    updates = []
    for line in sys.stdin:
        _, sha, ref, old = line.split()
        if ref.startswith("refs/heads/") and ref[11:] in profile["branches"]["protected"]:
            raise ValueError(f"protected branch: {ref}")
        if sha.strip("0"):
            if ref.startswith("refs/tags/"):
                sha = git("rev-parse", "--verify", sha + "^{commit}").strip()
            clean(sha)
            updates.append((sha, old))
    if not updates:
        return
    for name, argv, cwd, timeout in delivery_sync(profile) if delivery else ():
        print(f"pre-push: {name}", file=sys.stderr)
        if run_check(argv, cwd, timeout, stdin=subprocess.DEVNULL):
            raise ValueError("harness drift or policy error; resolve it before pushing")
    ids = strings(profile["gates"].get("pre-push", []), "pre-push")
    if not coexist:
        ids = ids + requirements(profile, remote, all(not old.strip("0") for _, old in updates))
    if ids or profile.get("evidence", {}).get("ui", {}).get("argv"):
        profile["gates"]["push-selection"] = list(dict.fromkeys(ids))
        args = argparse.Namespace(stage="push-selection", changed=None, extra=[])
        # Nested test repositories must not inherit the hook's Git directory.
        local_vars = set(git("rev-parse", "--local-env-vars").splitlines())
        env = {k: v for k, v in os.environ.items() if k not in local_vars}
        for name, argv, cwd, timeout in plan(profile, args):
            print(f"pre-push: {name}", file=sys.stderr)
            code = run_check(argv, cwd, timeout, env=env, stdin=subprocess.DEVNULL)
            if code:
                raise subprocess.CalledProcessError(code, argv)
    clean(updates[0][0])


if __name__ == "__main__":
    try:
        parser = argparse.ArgumentParser(description=__doc__)
        parser.add_argument("remote")
        parser.add_argument("--delivery", action="store_true", help="apply delivery policy from the installed hook")
        args = parser.parse_args()
        main(args.remote, delivery=args.delivery)
    except (OSError, ValueError, KeyError, IndexError, TypeError, subprocess.SubprocessError) as exc:
        sys.exit(f"push blocked: {exc}")
