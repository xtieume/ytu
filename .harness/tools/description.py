"""Check the rendered change description, without executing submitted content."""
import argparse
import json
import runpy
import os
from pathlib import Path
import re
import sys
import subprocess
from fnmatch import fnmatchcase
from urllib.parse import urlsplit

profile_path_for = runpy.run_path(str(Path(__file__).with_name("gates.py")))["profile_path_for"]

TITLES = (
    "Scope", "Summary", "Background and purpose", "Changes by component",
    "Related issues", "Feature and revision", "Verification", "Acceptance criteria",
    "Verification evidence", "Human review required", "Screenshots and Evidence",
    "Implementation decisions", "Review focus", "Rollout and recovery", "Checklist",
)


def visible_lines(body, *, include_definitions=False):
    fence = None
    for line in re.sub(r"<!--.*?(?:-->|\Z)", "", body, flags=re.S).splitlines():
        if fence:
            if re.fullmatch(r" {0,3}" + fence[0] + "{" + str(len(fence)) + r",}\s*", line):
                fence = None
            continue
        marker = re.match(r"^ {0,3}(`{3,}|~{3,})", line)
        if marker:
            fence = marker[1]
            continue
        # Markdown link definitions have no visible text.
        if not include_definitions and re.match(r"^ {0,3}\[[^]]+\]:", line):
            continue
        yield line


def errors(body):
    filled = {}
    current = None
    for line in visible_lines(body):
        if line.startswith("## "):
            current = line[3:].strip()
            if current in filled:
                return ["Duplicate heading: " + current]
            filled[current] = False
            continue
        line = line.strip()
        if not current or re.match(r"^(?:#|[-*] \[ \]|\| (?:Component or path|Environment|Requirement) \|)", line):
            continue
        value = line.strip("| -*_:.\t")
        if not any(c.isalnum() for c in value) or line.endswith(":"):
            continue
        if value.lower() in ("n/a", "na", "tbd", "todo", "none", "nothing", "not applicable"):
            continue
        filled[current] = True
    if tuple(filled) != TITLES:
        missing = [name for name in TITLES if name not in filled]
        return ["Expected 15 headings in template order. Missing: " + ", ".join(missing)]
    return ["Empty: " + key for key, ok in filled.items() if not ok]



def references(body):
    active = False
    refs = {}
    for line in visible_lines(body):
        if line.startswith("## "):
            active = line.strip() == "## Feature and revision"
        elif active and re.match(r"^ {0,3}(?:[-*] )?F-", line):
            match = re.fullmatch(r" {0,3}(?:[-*] )?(F-[0-9]{4}) r([1-9][0-9]*)(?:\s+.*)?", line)
            if not match or match[1] in refs:
                raise ValueError("Expected one distinct feature per line, e.g. F-0001 r3")
            refs[match[1]] = int(match[2])
    if not refs:
        raise ValueError("Feature and revision requires a line such as F-0001 r3")
    return refs


def spec_revision(front, key):
    ids = re.findall(r"^id[ \t]*:(.*)$", front, re.M)
    revisions = re.findall(r"^revision[ \t]*:(.*)$", front, re.M)
    if (not front.startswith("---\n") or ids != [" " + key] or len(revisions) != 1
            or not re.fullmatch(r" [1-9][0-9]*", revisions[0])):
        raise ValueError(f"{key}: invalid spec ID or revision")
    return int(revisions[0])


def allowed_paths(key, revision):
    record = json.loads(Path(f".harness/features/{key}/feature.json").read_bytes())
    spec = Path(f"docs/specs/{key}/spec.md")
    if not isinstance(record, dict) or record.get("id") != key or record.get("spec") != spec.as_posix():
        raise ValueError(f"{key}: wrong feature ID or spec path")
    front, sep, _ = spec.read_text(encoding="utf8").partition("\n---\n")
    if (not sep or spec_revision(front, key) != revision
            or type(record.get("revision")) is not int or record["revision"] != revision):
        raise ValueError(f"{key}: mismatched ID or stale revision")
    paths = record.get("allowed_paths")
    if not isinstance(paths, list) or any(not isinstance(p, str) or not p.strip() for p in paths):
        raise ValueError(f"{key}: invalid allowed_paths")
    return paths


def covers(path, pattern):
    # Match wildcards within a single component and ** across components.
    parts = path.split("/")
    positions = {0}
    for token in pattern.split("/"):
        if not positions:
            return False
        if token == "**":
            positions = set(range(min(positions), len(parts) + 1))
        else:
            positions = {i+1 for i in positions if i < len(parts) and fnmatchcase(parts[i], token)}
    return len(parts) in positions


def protected_patterns(ref):
    profile = profile_path_for(Path.cwd()).relative_to(Path.cwd()).as_posix()
    names = subprocess.check_output(["git", "ls-tree", "--name-only", ref, "--", profile], text=True)
    if not names.strip():
        return []
    raw = subprocess.check_output(["git", "show", f"{ref}:{profile}"])
    patterns = json.loads(raw).get("guard", {}).get("protected_files", [])
    if not isinstance(patterns, list) or any(
            not isinstance(item, str) or not item.strip() for item in patterns):
        raise ValueError("guard.protected_files must be a list of paths or globs")
    return patterns


def verify_protected_changes(body, changed, base, head):
    # A change to the policy itself must still honor the target branch policy.
    patterns = protected_patterns(base) + protected_patterns(head)
    protected = [name for name in changed if any(covers(name, p) for p in patterns)]
    if not protected:
        return
    section = None
    for line in visible_lines(body):
        if line.startswith("## "):
            section = line[3:].strip()
        if section != "Human review required":
            continue
        match = re.fullmatch(r"(?:[-*] )?Protected changes review: (https://[^\s<>]+)", line.strip())
        if match:
            link = urlsplit(match[1])
            if link.hostname and link.path.strip("/") and not link.username and not link.password:
                return
    raise ValueError(f"Protected changes require a review evidence link: {protected!r}")


def verify_features(body, base, head="HEAD", target=None):
    refs = references(body)
    trailers = subprocess.check_output(
        ["git", "show", "-s", "--format=%(trailers:key=Feature,valueonly)", head, "--"],
        text=True).strip("\n").splitlines()
    if sorted(trailers) != sorted(f"{key} r{rev}" for key, rev in refs.items()):
        raise ValueError("Feature trailers on source commit must match Feature and revision")
    paths = [p for key, revision in refs.items() for p in allowed_paths(key, revision)]
    if base is None:
        return
    if not re.fullmatch(r"[0-9a-fA-F]{40,64}", base):
        raise ValueError("expected base commit SHA")
    changed = subprocess.check_output(["git", "diff", "--name-only", "-z", "--no-renames",
                                       f"{base}...{head}", "--"])
    changed = [name for name in os.fsdecode(changed).split("\0") if name]
    extra = [name for name in changed if not any(covers(name, p) for p in paths)]
    if extra:
        raise ValueError(f"Changed files outside declared features: {extra!r}")
    if target is not None and not re.fullmatch(r"[0-9a-fA-F]{40,64}", target):
        raise ValueError("expected target commit SHA")
    verify_protected_changes(body, changed, target or base, head)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file", nargs="?", type=Path)
    parser.add_argument("--base", help="base commit SHA for local file coverage checks")
    args = parser.parse_args()
    if profile_path_for(Path.cwd()).parent.name == "proveit":
        sys.exit("Use the project's own change description and feature reference checks.")
    base = args.base
    target = None
    head = "HEAD"
    if args.file:
        body = args.file.read_text(encoding="utf8")
    elif os.getenv("GITHUB_EVENT_PATH"):
        pr = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_bytes())["pull_request"]
        head = pr.get("head", {}).get("sha") or ""
        body = pr["body"]
        base = pr["base"].get("sha") or ""
    else:
        if os.getenv("CI_MERGE_REQUEST_DESCRIPTION_IS_TRUNCATED") == "true":
            parser.error("GitLab truncated the description. Shorten it and rerun.")
        body = os.getenv("CI_MERGE_REQUEST_DESCRIPTION")
        base = os.getenv("CI_MERGE_REQUEST_DIFF_BASE_SHA", "")
        target = os.getenv("CI_MERGE_REQUEST_TARGET_BRANCH_SHA") or os.getenv("PROVEIT_TARGET_SHA") or None
        if os.getenv("CI_MERGE_REQUEST_TARGET_BRANCH_NAME") and not target:
            parser.error("fetch the GitLab target branch and supply PROVEIT_TARGET_SHA")
        head = os.getenv("CI_MERGE_REQUEST_SOURCE_BRANCH_SHA") or os.getenv("CI_COMMIT_SHA", "")
    if not args.file and not re.fullmatch(r"[0-9a-fA-F]{40,64}", head):
        parser.error("expected source commit SHA")
    problems = errors(body or "")
    if not problems:
        try:
            verify_features(body, base, head, target)
        except (ValueError, OSError, subprocess.CalledProcessError) as exc:
            problems.append(str(exc))
    for issue in problems:
        print(issue, file=sys.stderr)
    sys.exit(int(bool(problems)))
