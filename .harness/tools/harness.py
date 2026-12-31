"""Prepare a project command map. Discovery never executes project code."""
import argparse
from contextlib import contextmanager
from fnmatch import fnmatchcase
from functools import lru_cache
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import shlex
import shutil
import subprocess
import sys
import tempfile

profile_path_for = runpy.run_path(str(Path(__file__).with_name("gates.py")))["profile_path_for"]

TOOLS = ("harness", "policy", "catalog", "gates", "features", "push",
         "evidence", "lifecycle", "sync_agents", "ui_evidence", "description", "check")
COEXIST_FOLLOWUPS = (
    "Confirm the project's existing CI test entry point before integrating the Proveit gate.",
    "Decide whether to integrate Proveit with the project's pre-push hook.",
    "Use the project's PR template and feature references. Decide whether to integrate additional checks.",
)


TEMPLATE = """---
id: F-0000
title: "Feature"
revision: 1
issue: null
allowed_paths: []
required_checks: []
risk: low
---

## Overview

## Requirements

| REQ | Requirement | Dimension | Source | Quote |
| --- | --- | --- | --- | --- |
| REQ-0000-01 | | | | |

## Test cases

| ID | REQ | Type | Case | Preconditions | Steps | Expected | Distinguishes | Priority | Automation | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |

## Case review

## Out of scope
"""
SKIP = {"node_modules", "dist", "build", "vendor", "venv", "bin", "obj", "__pycache__", "target",
        "cache", "coverage"}
LOCKS = {"package-lock.json": "npm", "yarn.lock": "yarn", "pnpm-lock.yaml": "pnpm",
         "bun.lock": "bun", "bun.lockb": "bun"}
FILES = {"go.mod", "go.sum", "pyproject.toml", "requirements.txt", "uv.lock", "poetry.lock",
         "pubspec.yaml", "pubspec.lock", "package.json", "global.json", *LOCKS}
FEATURE = re.compile(r"F-[0-9]{4}")


def digest(raw):
    # Index text as Git stores it, regardless of core.autocrlf. Preserve binary inputs.
    if b"\0" not in raw:
        raw = raw.replace(b"\r\n", b"\n")
    return hashlib.sha256(raw).hexdigest()


def encode(value):
    return (json.dumps(value, indent=2, sort_keys=True, ensure_ascii=False) + "\n").encode()


def local(root, name):
    path = Path(name)
    if path.is_absolute() or ".." in path.parts:
        raise ValueError(f"expected a project-relative path: {name}")
    cursor = root
    for part in path.parts:
        cursor /= part
        if cursor.is_symlink():
            raise ValueError(f"refusing symlink: {cursor}")
    return cursor


def discovery_filter(root, patterns):
    """Additional project-relative globs. A ** segment matches zero or more levels."""
    if not isinstance(patterns, list):
        raise ValueError("discovery_ignore must be a list of project-relative globs")
    rules = []
    for pattern in patterns:
        if (not isinstance(pattern, str) or not pattern.strip() or "\\" in pattern
                or re.match(r"^[A-Za-z]:", pattern) or "\0" in pattern
                or any(part in ("", ".", "..") for part in pattern.rstrip("/").split("/"))):
            raise ValueError(f"invalid discovery_ignore glob: {pattern!r}")
        rules.append(tuple(pattern.rstrip("/").split("/")))

    @lru_cache(maxsize=4096)
    def matches(parts, rule):
        if not rule:
            return not parts
        if rule[0] == "**":
            return matches(parts, rule[1:]) or bool(parts) and matches(parts[1:], rule)
        return bool(parts) and fnmatchcase(parts[0], rule[0]) and matches(parts[1:], rule[1:])

    excluded = set()
    if (root / ".git").exists():
        listing = subprocess.run(["git", "ls-files", "-z", "--others", "--ignored",
                                  "--exclude-standard", "--directory"], cwd=root, capture_output=True)
        if listing.returncode:
            raise ValueError("cannot enumerate Git exclusions")
        excluded = {os.fsdecode(name).rstrip("/") for name in listing.stdout.split(b"\0") if name}

    def ignored(path):
        rel = path.relative_to(root)
        return rel.as_posix() in excluded or any(matches(rel.parts, rule) for rule in rules)

    return ignored


def node_tools(folder, root, package, ignored):
    current = folder
    while True:
        managers = {value for key, value in LOCKS.items() if not ignored(current / key) and (current / key).is_file()}
        manifest = current / "package.json"
        if not ignored(manifest) and manifest.is_file() and not manifest.is_symlink():
            declared = json.loads(manifest.read_bytes()).get("packageManager", "").split("@")[0]
            if declared:
                managers.add(declared)
        if managers or current == root:
            break
        current = current.parent
    if len(managers) > 1 or managers - set(LOCKS.values()):
        return [], "resolve-package-manager"
    tool = next(iter(managers), "npm")
    deps = set(package.get("devDependencies", {})) | set(package.get("dependencies", {}))
    commands = []
    if "test" in package.get("scripts", {}):
        commands.append([tool, "run", "test"])
    prefix = {"npm": ["npm", "exec", "--offline", "--"], "pnpm": ["pnpm", "exec"],
              "yarn": ["yarn", "exec"], "bun": ["bun", "run"]}[tool]
    if "vitest" in deps:
        commands.append(prefix + ["vitest", "run"])
    if "@playwright/test" in deps:
        commands.append(prefix + ["playwright", "test"])
    return commands, "candidate" if commands else "missing-runner"


def fail_walk(error):
    raise error


def discover(root, profile_bytes=None):
    inputs, runners, modules = {}, [], []
    profile = {}
    source = profile_path_for(root)
    if profile_bytes is not None or source.is_file():
        raw = profile_bytes if profile_bytes is not None else source.read_bytes()
        inputs[source.relative_to(root).as_posix()] = digest(raw)
        profile = json.loads(raw)
        groups = [("checks", profile.get("checks", {})),
                  ("verification.runners", profile.get("verification", {}).get("runners", {}))]
        for group, entries in groups:
            for key, entry in sorted(entries.items()):
                folder = local(root, entry.get("cwd", "."))
                state = "candidate" if folder.is_dir() else "missing-directory"
                runners.append({"ref": group + "." + key, "cwd": folder.relative_to(root).as_posix(),
                                "status": state})
    ignored = discovery_filter(root, profile.get("discovery_ignore", []))
    for base, dirs, names in os.walk(root, onerror=fail_walk):
        folder = Path(base)
        dirs[:] = sorted(d for d in dirs if not d.startswith(".") and d not in SKIP
                         and not ignored(folder / d) and not (folder / d).is_symlink())
        names = [n for n in names if not ignored(folder / n)]
        cwd = folder.relative_to(root).as_posix()
        refs = [item["ref"] for item in runners if item["cwd"] == cwd]
        if "manifest.json" in names and "package.json" not in names:
            extension = local(root, folder.relative_to(root) / "manifest.json")
            try:
                manifest = json.loads(extension.read_bytes())
            except (ValueError, UnicodeError):
                manifest = None
            if isinstance(manifest, dict) and manifest.get("manifest_version") in (2, 3):
                inputs[extension.relative_to(root).as_posix()] = digest(extension.read_bytes())
                tests = []
                if not ignored(folder / "tests"):
                    test_dir = local(root, folder.relative_to(root) / "tests")
                    tests = sorted(path.relative_to(folder).as_posix() for path in test_dir.glob("*.test.*")
                                   if path.suffix in (".js", ".cjs", ".mjs")
                                   and not ignored(path) and not path.is_symlink())
                modules.append({"cwd": cwd, "language": "javascript", "manifest": "manifest.json",
                                "profile_refs": refs, "fallback_argv": [["node", "--test", *tests]] if tests else [],
                                "status": "candidate" if tests else "missing-runner"})
        for name in sorted(names):
            if name not in FILES and not name.endswith(".csproj"):
                continue
            path = local(root, folder.relative_to(root) / name)
            if not path.is_file():
                raise ValueError(f"expected file: {path}")
            raw = path.read_bytes()
            inputs[path.relative_to(root).as_posix()] = digest(raw)
            status = "candidate"
            if name == "package.json":
                package = json.loads(raw)
                lang = "typescript" if "typescript" in (package.get("devDependencies") or {}) else "javascript"
                commands, status = node_tools(folder, root, package, ignored)
            elif name == "go.mod":
                lang, commands = "go", [["go", "test", "-count=1", "./..."]]
            elif name == "pubspec.yaml":
                lang = "dart"
                commands = [["flutter" if b"sdk: flutter" in raw else "dart", "test"]]
            elif name.endswith(".csproj"):
                lang, commands = "dotnet", [["dotnet", "test", name]]
            elif name == "pyproject.toml" or (name == "requirements.txt" and "pyproject.toml" not in names):
                lang, commands = "python", [["python3", "-m", "pytest"]]
            else:
                continue
            modules.append({"cwd": cwd, "language": lang, "manifest": name,
                            "profile_refs": refs, "fallback_argv": commands, "status": status})
    return {"schema": 1, "inputs": inputs, "modules": modules, "runners": runners}


def feature_ids(specs):
    ids = set()
    if specs.exists():
        for entry in specs.iterdir():
            key = entry.name.removesuffix(".md")
            if not FEATURE.fullmatch(key):
                continue
            if key in ids:
                raise ValueError(f"duplicate flat/folder feature: {key}")
            ids.add(key)
    return ids


def new_spec(specs, ids, args, template):
    title = (args.title or "").strip()
    if not title or len(title.splitlines()) > 1:
        raise ValueError("feature requires a one-line --title")
    number = max((int(key[2:]) for key in ids), default=0) + 1
    key = args.id or f"F-{number:04d}"
    if not FEATURE.fullmatch(key) or key == "F-0000" or key in ids:
        raise ValueError(f"invalid or occupied feature ID: {key}")
    if not re.search(r"^id: F-0000$", template, re.M) or not re.search(r"^title: .*", template, re.M):
        raise ValueError("adapt the existing template manually (expected id: F-0000 and title)")
    text = template.replace("F-0000", key).replace("REQ-0000-", "REQ-" + key[2:] + "-")
    text = re.sub(r"^title: .*", lambda _: "title: " + json.dumps(title, ensure_ascii=False),
                  text, count=1, flags=re.M)
    return specs / key / "spec.md", text.encode()


def index_features(root, specs, ids, previous, changes):
    result = {}
    spec_revision = runpy.run_path(str(Path(__file__).with_name("description.py")))["spec_revision"]
    for key in sorted(ids):
        folder = local(root, specs.relative_to(root) / key / "spec.md")
        flat = local(root, specs.relative_to(root) / (key + ".md"))
        if flat.is_file():
            continue  # Existing flat specs remain governed by the project.
        raw = changes[folder] if folder in changes else folder.read_bytes()
        text = raw.decode("utf8").replace("\r\n", "\n")
        front, sep, body = text.partition("\n---\n")
        if not sep:
            raise ValueError(f"{key}: invalid spec ID or revision")
        rev = spec_revision(front, key)
        reqs = re.findall(r"^\|\s*(REQ-[0-9]+-[0-9]+)\s*\|", body.split("## Test cases")[0], re.M)
        if len(set(reqs)) != len(reqs) or any(not req.startswith("REQ-" + key[2:] + "-") for req in reqs):
            raise ValueError(f"{key}: duplicate or mismatched requirements")
        item = {"revision": rev, "spec": digest(raw), "requirements": reqs}
        before = previous.get(key)
        if before and any(before.get(k) != v for k, v in item.items()) and item["revision"] <= before["revision"]:
            raise ValueError(f"{key}: increment revision before syncing changed spec")
        result[key] = item
    missing = sorted(previous.keys() - result.keys())
    if missing:
        raise ValueError(f"feature removal needs explicit reconciliation: {missing}")
    profile = profile_path_for(root)
    config = json.loads(changes[profile] if profile in changes else profile.read_bytes())
    checks = set(config.get("checks", {})) | set(config.get("verification", {}).get("runners", {}))
    registry = runpy.run_path(str(Path(__file__).with_name("features.py")))
    registry["reconcile_features"](root, specs, result, previous, changes, checks, local, encode, digest)
    return result


def publish(path, raw):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as handle:
        temp = Path(handle.name)
        try:
            handle.write(raw)
            handle.close()
            temp.chmod(0o755 if path.name in ("harness", "pre-push") else 0o644)
            os.replace(temp, path)
        finally:
            temp.unlink(missing_ok=True)


def detect(root):
    hosts = set()
    if (root / ".git").exists():
        git = subprocess.run(["git", "-C", str(root), "config", "--local", "--get-regexp",
                              r"^remote\..*\.url$"], capture_output=True, text=True)
        for line in git.stdout.splitlines():
            host = re.search(r"(?:@|://)([^:/\s]+)", line)
            if host:
                hosts.update(h for h in ("github", "gitlab") if h in host[1].lower().split("."))
    if not hosts:
        if (root / ".github").exists():
            hosts.add("github")
        if (root / ".gitlab-ci.yml").exists() or (root / ".gitlab").exists():
            hosts.add("gitlab")
    return "both" if len(hosts) == 2 else next(iter(hosts), "github")


def launcher_name(root):
    fallback, index = ".harness/harness", root / ".harness/index.json"
    managed = json.loads(index.read_bytes()).get("managed", {}) if index.is_file() else {}
    return fallback if (root / "scripts/harness").is_dir() or fallback in managed else "scripts/harness"


def launcher_text(raw, name):
    if name == "scripts/harness":
        return raw
    return re.sub(rb"(?:[.]/)?scripts/harness(?![.a-zA-Z0-9_/])", ("./" + name).encode(), raw)


def ignore_runs(root, changes, patterns, folder="."):
    path = local(root, f"{folder}/.gitignore")
    raw = path.read_bytes() if path.exists() else b""
    missing = [pattern.encode() for pattern in patterns if pattern.encode() not in raw.splitlines()]
    if missing:
        line = b"\r\n" if b"\r\n" in raw else b"\n"
        changes[path] = raw + (line if raw and not raw.endswith(b"\n") else b"") + line.join(missing) + line


def read_index(path):
    if not path.exists():
        return {}
    old = json.loads(path.read_bytes())
    if not isinstance(old, dict):
        raise ValueError(f"{path} belongs to another tool; preserve and reconcile")
    stamp = old.pop("generated_sha256", None)
    if old.get("schema") != 1 or stamp != digest(encode(old)):
        raise ValueError(f"manual changes or incompatible index: {path}; preserve and reconcile")
    return old


def executable_attributes(root, args, changes, names, folder="."):
    attributes = local(root, f"{folder}/.gitattributes")
    original = attributes.read_bytes() if attributes.exists() else b""
    content = original
    for name in names:
        path = local(root, f"{folder}/{name}")
        data = changes[path] if path in changes else path.read_bytes()
        # Outside Git, check mode compares portable content. Setup still
        # repairs executable bytes, and Git checkouts must be runnable.
        if b"\r\n" in data and (not args.check or (root / ".git").exists()):
            changes[path] = data.replace(b"\r\n", b"\n")
        rule = f"/{name} text eol=lf".encode()
        if rule not in content.splitlines():
            if content and not content.endswith(b"\n"):
                content += b"\n"
            content += rule + b"\n"
    if content != original:
        changes[attributes] = content


def reconcile_coexist(root, args, profile_path):
    if args.action == "feature":
        raise ValueError("use the project's existing spec workflow; Proveit feature scaffolding is disabled")
    folder = profile_path.parent.relative_to(root).as_posix()
    dest = local(root, f"{folder}/index.json")
    old = read_index(dest)
    platform = args.platform or old.get("platform") or detect(root)
    source = Path(__file__).resolve()
    bundled = source == root / folder / "tools/harness.py"
    if bundled and not old:
        raise ValueError("run setup from the installed skill")
    changes = {}
    managed = dict(old.get("managed", {}))
    launcher = f"{folder}/harness"
    base = source.parents[1] / "assets/proveit"
    files = {}
    if not bundled:
        files = {f"{folder}/tools/{module}.py": source.with_name(module + ".py").read_bytes()
                 for module in TOOLS}
        files.update({
            launcher: launcher_text((base / "scripts/harness").read_bytes(), launcher)
            .replace(b'/.." && pwd', b'/../.." && pwd')
            .replace(b'.harness/tools/', f'{folder}/tools/'.encode()),
            f"{folder}/tools/LICENSE": (base / ".harness/tools/LICENSE").read_bytes(),
        })
    for name in sorted(managed.keys() | files.keys()):
        path = local(root, name)
        current = path.read_bytes() if path.exists() else None
        raw = files.get(name)
        if raw is not None and current is not None and digest(current) == digest(raw):
            managed[name] = digest(raw)
            continue
        if name in managed and (current is None or digest(current) != managed[name]):
            raise ValueError(f"managed file changed or missing: {name}")
        if raw is not None:
            if current is not None and name not in managed:
                raise ValueError(f"preserve occupied path: {name}")
            changes[path] = raw
            managed[name] = digest(raw)
    if launcher not in managed:
        raise ValueError("missing managed Proveit launcher; rerun setup from the installed skill")
    launcher_path = local(root, launcher)
    if launcher_path not in changes and not os.access(launcher_path, os.X_OK):
        raise ValueError(f"restore executable permissions: {launcher}")
    executable_attributes(root, args, changes, ("harness",), folder)

    policy = runpy.run_path(str(source.with_name("policy.py")))
    if profile_path.exists():
        raw = profile_path.read_bytes()
        profile = json.loads(raw)
        policy["validate"](profile, policy["schema"](), "profile")
    else:
        if old:
            raise ValueError("restore the missing Proveit profile")
        profile, _ = policy["prepare"](
            {"schema": 1, "checks": {}}, platform, discover(root)["modules"], {})
        profile["discovery"] = "manual"
        profile["project"]["name"] = root.name
        adapter = f"{folder}/verify.sh"
        profile["verification"]["adapter"] = adapter
        if not local(root, adapter).exists():    # Owned by the project from here on, like a regular install.
            changes[local(root, adapter)] = (source.parents[1] / "assets/adapters/goalrun.sh").read_bytes().replace(
                b".harness/tools/", f"{folder}/tools/".encode())
        profile["guard"]["protected_files"] = [f"{folder}/**"]
        raw = encode(profile)
        changes[profile_path] = raw

    profile_reasons(profile, "completion")
    profile_reasons(profile, "ungated")
    mapping = discover(root, raw)
    catalog = runpy.run_path(str(source.with_name("catalog.py")))
    mapping.update(catalog["coexist_catalog"](root, folder, changes, local, digest, old,
                                             COEXIST_FOLLOWUPS))
    mapping.update(platform=platform, managed=managed)
    mapping["generated_sha256"] = digest(encode(mapping))
    if not dest.exists() or digest(dest.read_bytes()) != digest(encode(mapping)):
        changes[dest] = encode(mapping)
    ignore_runs(root, changes, ["/gate-runs.json"], folder)
    if dest in changes:
        changes[dest] = changes.pop(dest)
    return write_changes(root, args, changes, mapping)


def install(root, args, old, changes):
    platform = args.platform or old.get("platform") or detect(root)
    managed = dict(old.get("managed", {}))
    launcher = launcher_name(root)
    if launcher != "scripts/harness" and (root / "scripts/harness").is_dir():
        managed.pop("scripts/harness", None)
    if old.get("platform") and platform not in (old["platform"], "both"):
        raise ValueError("use --platform both to add a second provider without deleting existing automation")
    source = Path(__file__).resolve()
    assets = source.parents[1] / "assets"
    bundled = source == root / ".harness/tools/harness.py"
    if bundled and (not managed or platform != old.get("platform")):
        raise ValueError("run init from the installed skill to install platform assets")
    adapter = local(root, ".harness/verify.sh")
    if not adapter.is_file():
        if bundled or (root / ".harness/index.json").exists():
            raise ValueError("missing project verifier: .harness/verify.sh")
        changes[adapter] = (assets / "adapters/goalrun.sh").read_bytes()
    elif not bundled and digest(adapter.read_bytes()) == "fc618c9b663e72865bba066920756899db2db22bfb56248697b271ce31b0afe1":
        changes[adapter] = (assets / "adapters/goalrun.sh").read_bytes()
    if not bundled:
        base = assets / "proveit"
        files = {name: base / name for name in (
            "AGENTS.md", ".githooks/pre-push", ".harness/tools/LICENSE")}
        files[launcher] = base / "scripts/harness"
        legacy = ".harness/tools/implement-feature.md.tmpl"
        if legacy in managed:
            previous = local(root, legacy)
            if previous.is_file():
                if digest(previous.read_bytes()) != managed[legacy]:
                    raise ValueError("preserve manual changes to " + legacy)
                changes[previous] = None
            del managed[legacy]
        registry = runpy.run_path(str(source.with_name("lifecycle.py")))["TEMPLATES"]
        for key, name in registry.items():
            files[f".harness/tools/templates/{key}.md"] = assets / name
        files[".harness/tools/templates/workflow.md"] = assets / "workflow.md"
        for module in TOOLS:
            files[f".harness/tools/{module}.py"] = source.with_name(module + ".py")
        files[".harness/profile.schema.json"] = base / ".harness/profile.schema.json"
        if platform in ("github", "both"):
            for name in (".github/ISSUE_TEMPLATE/feature.yml", ".github/PULL_REQUEST_TEMPLATE.md",
                         ".github/workflows/description.yml", ".github/workflows/harness.yml"):
                files[name] = base / name
        if platform in ("gitlab", "both"):
            for name in (".gitlab/issue_templates/Feature.md", ".gitlab/merge_request_templates/Default.md",
                         ".gitlab-ci.yml"):
                files[name] = assets / "gitlab" / name
            ci = local(root, ".gitlab-ci.yml")
            if args.action == "setup" and not ci.exists() and ci.name not in managed and ".gitlab/proveit.yml" not in managed:
                changes[ci] = b'include:\n  - local: "/.gitlab/proveit.yml"\n'
                files[".gitlab/proveit.yml"] = files.pop(ci.name)
            elif ci.exists() and ci.name not in managed and digest(ci.read_bytes()) != digest(files[ci.name].read_bytes()):
                files[".gitlab/proveit.yml"] = files.pop(ci.name)
        for name, src in files.items():
            path = local(root, name)
            raw = src.read_bytes()
            if name == launcher or name == "AGENTS.md" or name.startswith(".harness/tools/templates/"):
                raw = launcher_text(raw, launcher)
            current = path.read_bytes() if path.exists() else None
            if current is not None and digest(current) == digest(raw):
                managed[name] = digest(raw)
                continue
            if current is not None:
                if name not in managed and not name.startswith(".harness/tools/"):
                    if name in (".github/workflows/description.yml", ".github/workflows/harness.yml", ".gitlab/proveit.yml"):
                        raise ValueError("workflow name occupied; preserve it and reconcile before init")
                    if name == launcher and name != "scripts/harness":
                        raise ValueError(f"scripts/harness and {name} both belong to the project; move one before setup")
                    print("preserve project file", name)
                    continue
                if digest(current) != managed.get(name):
                    raise ValueError(f"manual change: {name}; preserve and reconcile")
            changes[path] = raw
            managed[name] = digest(raw)
    for name, stamp in managed.items():
        path = local(root, name)
        if name in (launcher, ".githooks/pre-push") and path not in changes and not os.access(path, os.X_OK):
            raise ValueError(f"restore executable permissions: {name}")
        if path not in changes and (not path.is_file() or digest(path.read_bytes()) != stamp):
            raise ValueError(f"managed file changed or missing: {name}")
    if ".gitlab/proveit.yml" in managed:
        ci = local(root, ".gitlab-ci.yml")
        raw = changes[ci] if ci in changes else ci.read_bytes() if ci.exists() else b""
        # Only extend a single, unambiguous top-level block list. Never
        # reinterpret flow-style YAML, aliases or a project's stage ordering.
        block = re.findall(rb"(?m)^include:[ \t]*\n((?:  [^\n]*\n?)+)", raw)
        target = b'  - local: "/.gitlab/proveit.yml"\n'
        linked = len(block) == 1 and any(
            line.strip().replace(b'"', b'').replace(b"'", b"") in
            (b"- local: /.gitlab/proveit.yml", b"- local: .gitlab/proveit.yml")
            for line in block[0].splitlines() if line.startswith(b"  - "))
        if not linked:
            if (not bundled and len(block) == 1 and block[0].startswith(b"  - ")
                    and b"proveit.yml" not in raw and b"stages:" not in raw):
                start = raw.index(b"\n", re.search(rb"(?m)^include:", raw).start()) + 1
                changes[ci] = raw[:start] + target + raw[start:]
            else:
                print('Add under include in .gitlab-ci.yml: - local: "/.gitlab/proveit.yml"')
                if args.check:
                    raise ValueError("GitLab include missing")
    return {"platform": platform, "managed": managed}


def prepare_profile(root, old, changes, platform):
    path = profile_path_for(root)
    if path.exists():
        profile = json.loads(path.read_bytes())
        if profile.get("discovery") != "auto":
            return discover(root)
    else:
        if path.relative_to(root).as_posix() in old.get("inputs", {}):
            raise ValueError("missing project profile; restore it before syncing")
        profile = {"schema": 1, "discovery": "auto", "checks": {}}
    if not old and "entry_limits" not in profile:
        profile["entry_limits"] = {}
        for name in ("AGENTS.md", "CLAUDE.md"):
            # A longer existing file must not block setup. Its current length becomes the limit.
            entry = local(root, name)
            lines = len(entry.read_text(encoding="utf8").splitlines()) if entry.is_file() else 0
            profile["entry_limits"][name] = max(200, lines)
    checks = profile.setdefault("checks", {})
    generated = {}
    for name, signature in old.get("generated_checks", {}).items():
        if name in checks and digest(encode(checks[name])) == signature:
            del checks[name]
    for module in discover(root)["modules"]:
        for number, argv in enumerate(module["fallback_argv"], 1):
            name = f"{module['cwd']}/{module['manifest']}:{number}"
            if name not in checks:
                checks[name] = {"cwd": module["cwd"], "argv": argv, "timeout": 300}
                generated[name] = digest(encode(checks[name]))
    policy = runpy.run_path(str(Path(__file__).with_name("policy.py")))
    profile, generated_gate = policy["prepare"](profile, platform, discover(root)["modules"], old)
    launcher, protected = launcher_name(root), profile.get("guard", {}).get("protected_files", [])
    if "scripts/harness" in protected and launcher not in protected:
        protected.append(launcher)
    raw = encode(profile)
    if path.exists() and profile == json.loads(path.read_bytes()):
        raw = path.read_bytes()
    else:
        changes[path] = raw
    mapping = discover(root, raw)
    mapping["generated_checks"] = generated
    mapping["generated_test_gate"] = generated_gate
    return mapping


def reconcile(root, args):
    active_profile = profile_path_for(root)
    if active_profile.parent != root / ".harness":
        return reconcile_coexist(root, args, active_profile)
    dest = local(root, ".harness/index.json")
    specs = local(root, "docs/specs")
    template = local(root, "docs/specs/_template.md")
    legacy = local(root, ".harness/goalrun.json")
    if legacy.is_file() and not dest.exists():
        if args.check:
            raise ValueError("upgrade using the installed harness before checking")
        previous = json.loads(legacy.read_bytes())
        if previous.pop("generated_sha256", None) != digest(encode(previous)):
            raise ValueError("preserve manually edited legacy index")
        changes_legacy = previous
    else:
        changes_legacy = {}
    ids = feature_ids(specs)
    changes = {}
    old = changes_legacy
    if dest.exists():
        old = read_index(dest)
    if args.action in ("setup", "init", "sync"):
        ignore_runs(root, changes, (".testcases/runs/", ".testcases/goalrun.lock", ".harness/gate-runs.json"))
    installed = install(root, args, old, changes)
    if args.action == "setup":
        names = (launcher_name(root), ".githooks/pre-push")
        executable_attributes(root, args, changes, (name for name in names if name in installed["managed"]))
    mapping = prepare_profile(root, old, changes, installed["platform"])
    if args.action == "setup":
        legacy_include = local(root, ".goalrun-include")
        rules = local(root, ".goalrunignore")
        profile_path = profile_path_for(root)
        active = json.loads(changes.get(profile_path) or profile_path.read_bytes())
        defaults = runpy.run_path(str(Path(__file__).with_name("policy.py")))["DEFAULTS"]
        if legacy_include.is_file() and not rules.exists() and active["packages"]["goalrun"] == defaults["packages"]["goalrun"]:
            lines = legacy_include.read_text(encoding="utf8").splitlines()
            if any(line.startswith("!") for line in lines):
                print("preserve legacy include exceptions for manual reconciliation")
            else:
                migrated = []
                for line in lines:
                    if not line.strip() or line.startswith("#"):
                        migrated.append(line)
                        continue
                    migrated.append("!" + line)
                    migrated.append("!" + line.rstrip("/") + "/**")
                changes[rules] = ("\n".join(migrated) + "\n").encode()
                changes[legacy_include] = None
    mapping.update(installed)
    catalog = runpy.run_path(str(Path(__file__).with_name("catalog.py")))
    mapping.update(catalog["catalog"](root, changes, local, digest, old, mapping))
    profile_path = profile_path_for(root)
    profile = json.loads(changes.get(profile_path) or profile_path.read_bytes())
    policy = runpy.run_path(str(Path(__file__).with_name("policy.py")))
    visible_lines = runpy.run_path(str(Path(__file__).with_name("description.py")))["visible_lines"]
    policy["lint_instructions"](root, profile, mapping["skills"], changes, local, visible_lines)
    if args.action == "feature":
        path, raw = new_spec(specs, ids, args, template.read_text(encoding="utf8") if template.exists() else TEMPLATE)
        changes[path] = raw
        ids.add(path.parent.name)
    mapping["features"] = index_features(root, specs, ids, old.get("features", {}), changes)
    for key, item in mapping["features"].items():
        path = local(root, f".harness/features/{key}/feature.json")
        record = json.loads(changes[path] if path in changes else path.read_bytes())
        for kind in ("rules", "skills"):
            refs = record.get(kind, sorted(mapping[kind]))
            if kind == "skills" and isinstance(refs, list) and "create-feature" not in mapping[kind]:
                refs = [mapping["workflow"]["skills"]["define-feature"] if ref == "create-feature" else ref
                        for ref in refs]
            if not isinstance(refs, list) or not refs or set(refs) - mapping[kind].keys():
                raise ValueError(f"{key}: missing or unknown {kind}")
            # Stage dependencies supplement the feature's project-specific links.
            applicable = set(refs).union(mapping["workflow"][kind].values())
            item[kind] = {name: mapping[kind][name]["sha256"] for name in sorted(applicable)}
    if old and mapping != old:
        print("Verification inputs changed. Recheck affected requirements before whole-ledger verification.")
    mapping["generated_sha256"] = digest(encode(mapping))
    if not dest.exists() or digest(dest.read_bytes()) != digest(encode(mapping)):
        changes[dest] = encode(mapping)
    if not template.exists():
        changes[template] = TEMPLATE.encode()
    # Publish the index last so an interrupted update is detectable.
    if dest in changes:
        changes[dest] = changes.pop(dest)
    return write_changes(root, args, changes, mapping)


def write_changes(root, args, changes, mapping):
    backups = {}
    created_dirs = set()
    if not args.check:
        for path in changes:
            backups[path] = (path.read_bytes(), path.stat().st_mode) if path.exists() else None
            parent = path.parent
            while not parent.exists():
                created_dirs.add(parent)
                parent = parent.parent
    attempted = []
    try:
        for path, raw in changes.items():
            print(("would " if args.check else "") + ("retire " if raw is None else "write ")
                  + path.relative_to(root).as_posix())
            if args.check:
                continue
            if raw is None:
                path.unlink()
            else:
                publish(path, raw)
            attempted.append(path)
    except (OSError, KeyboardInterrupt):
        for path in reversed(attempted):
            backup = backups[path]
            if backup is None:
                path.unlink(missing_ok=True)
            else:
                raw, mode = backup
                publish(path, raw)
                path.chmod(mode)
        for directory in sorted(created_dirs, key=lambda path: -len(path.parts)):
            if directory.is_dir() and not any(directory.iterdir()):
                directory.rmdir()
        raise
    for path, raw in changes.items():
        if raw is None and not args.check and path.parent.is_dir() and not any(path.parent.iterdir()):
            path.parent.rmdir()
    print(f"{len(mapping['modules'])} modules, {len(mapping['runners'])} profile references; no tests executed")
    return int(args.check and bool(changes))


@contextmanager
def project_lock(root):
    if os.name == "nt":
        import ctypes
        from ctypes import wintypes
        # Global namespace spans sessions and does not depend on TEMP or TMP.
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        create = kernel.CreateMutexW
        create.argtypes = (wintypes.LPVOID, wintypes.BOOL, wintypes.LPCWSTR)
        create.restype = wintypes.HANDLE
        kernel.WaitForSingleObject.argtypes = (wintypes.HANDLE, wintypes.DWORD)
        kernel.WaitForSingleObject.restype = wintypes.DWORD
        kernel.ReleaseMutex.argtypes = kernel.CloseHandle.argtypes = (wintypes.HANDLE,)
        key = digest(os.fsencode(os.path.normcase(root)))
        handle = create(None, False, rf"Global\ProveitHarness-{key}")
        if not handle:
            raise ctypes.WinError(ctypes.get_last_error())
        try:
            result = kernel.WaitForSingleObject(handle, 0)
            if result == 258:  # WAIT_TIMEOUT
                raise BlockingIOError("project synchronization already in progress")
            if result not in (0, 0x80):  # Acquired or abandoned by a terminated owner.
                raise ctypes.WinError(ctypes.get_last_error())
            try:
                yield
            finally:
                kernel.ReleaseMutex(handle)
        finally:
            kernel.CloseHandle(handle)
    else:
        import fcntl
        fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            yield
        finally:
            os.close(fd)


# Only an exact match can replace the previous stock hook.
LEGACY_PUSH_HOOK = b'#!/bin/sh\nset -eu\ncd "$(git rev-parse --show-toplevel)"\npython3 -I .harness/tools/harness.py sync --check --root .\nexec python3 -I .harness/tools/push.py "$1"\n'


def setup_summary(root):
    """Install only our own pre-push hook, never activate unrelated hooks."""
    folder = profile_path_for(root).parent
    index = json.loads((folder / "index.json").read_bytes())
    if folder != root / ".harness":
        print(f"Proveit coexists with the native harness. Run ./{folder.relative_to(root).as_posix()}/harness status")
        return report_setup(root, COEXIST_FOLLOWUPS)
    if launcher_name(root) != "scripts/harness":
        print(f"Run ./{launcher_name(root)} status")
    pending = []
    for name in ("AGENTS.md", launcher_name(root), ".githooks/pre-push"):
        if name not in index["managed"]:
            pending.append(f"review project integration: {name}")
    if (root / ".git").exists():
        def git(*args):
            return subprocess.check_output(["git", "-C", str(root), *args], text=True).strip()
        hooks = Path(git("rev-parse", "--path-format=absolute", "--git-path", "hooks"))
        source = root / ".githooks/pre-push"
        target = hooks / "pre-push"
        if hooks.is_symlink() or target.is_symlink():
            pending.append("review linked Git hooks")
        elif subprocess.run(["git", "-C", str(root), "config", "--get", "core.hooksPath"],
                            stdout=subprocess.DEVNULL).returncode != 1:
            pending.append("integrate configured hooks directory")
        elif target.exists():
            if (".githooks/pre-push" in index["managed"] and target.is_file()
                    and os.access(target, os.X_OK) and target.stat().st_nlink == 1
                    and target.read_bytes() != source.read_bytes()
                    and target.read_bytes().replace(b"\r\n", b"\n") in (source.read_bytes(), LEGACY_PUSH_HOOK)):
                publish(target, source.read_bytes())
            if not target.is_file() or target.read_bytes() != source.read_bytes() or not os.access(target, os.X_OK):
                pending.append("review active pre-push hook")
        elif ".githooks/pre-push" in index["managed"]:
            hooks.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as stream:
                stream.write(source.read_bytes())
            target.chmod(0o755)
            print("enabled local pre-push hook")
    else:
        pending.append("no Git checkout; rerun setup after git init")
    print(f"{index['platform']}: {len(index['rules'])} rules, {len(index['skills'])} skills")
    return report_setup(root, pending)


def report_setup(root, pending):
    for task in pending:
        print("agent follow-up:", task)
    blockers, waived = completion_report(root)
    for note in waived:
        print("waived:", note)
    for note in blockers:
        print("not complete:", note)
    if blockers or pending:
        print("setup only scaffolded the harness; it is NOT complete. Read the project, "
              "write its real commands and rules, then run `status` until it is clean.")
    else:
        print("scaffolding and mechanical checks pass; confirm the commands ran for real before reporting done.")
    return 0


def resolvable(root, check):
    """A declared check can run only if its directory and program resolve."""
    cwd = (root / check.get("cwd", ".")).resolve()
    argv = check.get("argv") or []
    if not cwd.is_dir() or not argv:
        return False
    program = argv[0]
    if Path(program).is_absolute():
        return Path(program).is_file() and os.access(program, os.X_OK)
    if "/" in program or program in (".", ".."):
        target = cwd / program
        return target.is_file() and os.access(target, os.X_OK)
    search_path = os.environ.get("PATH")
    if search_path is not None:
        search_path = os.pathsep.join(str(cwd / entry) for entry in search_path.split(os.pathsep))
    return shutil.which(program, path=search_path) is not None


def gate_signature(check):
    """Must match gates.py: bind a recorded outcome to its command and directory."""
    return hashlib.sha256(json.dumps([check.get("cwd", "."), check.get("argv", [])],
                                     sort_keys=True, ensure_ascii=False).encode()).hexdigest()


def profile_reasons(profile, key):
    reasons = profile.get(key, {})
    if not isinstance(reasons, dict) or any(not isinstance(reason, str) or not reason.strip()
                                            for reason in reasons.values()):
        raise ValueError(f"profile.{key} must map item names to non-empty reasons")
    return reasons


def completion_report(root):
    """Mechanical readiness audit. Each blocker is waivable with a stated reason."""
    path = profile_path_for(root)
    index = json.loads((path.parent / "index.json").read_bytes())
    profile = json.loads(path.read_bytes())
    waivers = profile_reasons(profile, "completion")
    checks = profile.get("checks", {}) if isinstance(profile.get("checks"), dict) else {}
    runners = profile.get("verification", {}).get("runners", {}) if isinstance(
        profile.get("verification", {}).get("runners"), dict) else {}

    def definition(name):           # a gate name's check, checks first then verification.runners
        found = checks.get(name)
        if not isinstance(found, dict):
            found = runners.get(name)
        return found if isinstance(found, dict) else None

    gates = profile.get("gates", {}) if isinstance(profile.get("gates"), dict) else {}
    test_checks = gates.get("test") if isinstance(gates.get("test"), list) else []
    ledger = {}
    ledger_path = path.parent / "gate-runs.json"
    if ledger_path.is_file():
        try:
            loaded = json.loads(ledger_path.read_bytes())
            ledger = loaded if isinstance(loaded, dict) else {}
        except ValueError:
            ledger = {}
    blockers, waived = [], []

    def item(key, failed, message):
        if not failed:
            return
        (waived.append(f"{key}: {waivers[key]} [{message}]") if key in waivers
         else blockers.append(f"{key}: {message}"))

    def current_run(name):
        check = definition(name)
        entry = ledger.get(name)
        if (isinstance(check, dict) and isinstance(entry, dict)
                and entry.get("sig") == gate_signature(check)):
            return entry
        return {}

    def proven(name):
        # A real pass and a deliberate failure of the exact current command.
        entry = current_run(name)
        return entry.get("pass") and entry.get("fail")

    def latest_failed(name):
        entry = current_run(name)
        if "last_exit" in entry:
            return entry["last_exit"] != 0
        # A same-second tie in an older ledger does not prove recovery.
        failed, passed = entry.get("fail"), entry.get("pass")
        return isinstance(failed, str) and (not isinstance(passed, str) or failed >= passed)

    item("no_tests", not test_checks,
         "no check in the test gate; wire a test command traced to the project or record a reason")

    # Defer structural validation to gates.py itself rather than re-deriving its
    # rules: a stage it cannot plan cannot run, whatever the cause (bad timeout,
    # cwd, argv, areas, a duplicate or unknown name, a non-list stage). --plan
    # validates and prints the names without running any project command.
    gates_tool = Path(__file__).with_name("gates.py")
    rejected, rejected_stages = [], set()
    for stage, names in gates.items():
        if not names:
            continue                             # an empty stage keeps its existing handling
        plan = subprocess.run([sys.executable, "-I", str(gates_tool), stage, "--plan"],
                              cwd=root, capture_output=True, text=True)
        if plan.returncode != 0:
            reason = (plan.stderr.strip().splitlines() or ["rejected by gates.py"])[-1]
            rejected.append(f"{stage}: {reason}")
            rejected_stages.add(stage)
    # --plan accepts a well-formed stage but does not check whether each program
    # can actually be executed, so resolvable() still guards that.
    unexecutable = sorted({name for stage, names in gates.items() if isinstance(names, list)
                           for name in names
                           if isinstance(definition(name), dict) and not resolvable(root, definition(name))})
    detail = []
    if rejected:
        detail.append("gates.py cannot plan " + "; ".join(sorted(rejected)))
    if unexecutable:
        detail.append("program cannot run: " + ", ".join(unexecutable))
    item("untested", bool(detail), " / ".join(detail))
    # status cannot see whether a command exercises anything, so it reads the
    # ledger gates.py writes when it actually runs a check. A real test must
    # produce both a pass and a deliberate failure of the same command; a gate
    # that can only ever exit 0 (no tests) cannot, and stays blocked.
    unproven = sorted(name for name in test_checks if name not in unexecutable
                      and "test" not in rejected_stages and not proven(name))
    item("no_test_run", bool(unproven),
         "the test gate is not proven by real runs: " + ", ".join(unproven)
         + "; run it with gates.py for a real pass and for a deliberate failure of the same command, "
           "or record a reason")
    for stage, names in sorted(gates.items()):
        if stage not in rejected_stages and isinstance(names, list):
            failed = [name for name in names if latest_failed(name)]
            if failed:
                blockers.append(f"failed_gate: {stage} ({', '.join(failed)})")
    overview = index.get("workflow", {}).get("rules", {}).get("00-project-overview")
    overview_path = index.get("rules", {}).get(overview, {}).get("path") if overview else None
    item("generic_overview", bool(overview_path) and overview_path in index.get("scaffolds", {}),
         "00-project-overview is still the shipped frame; rewrite it for this project")
    if test_checks:
        gate_targets = [["gates.py", "test"]]
        # Only a launcher Proveit installed: a project can have its own scripts/harness.
        gate_targets += [[name, "gate", "test"] for name in index.get("managed", {})
                         if name in ("scripts/harness", ".harness/harness", ".harness/proveit/harness")]
        targets = []
        for name in test_checks:
            check = definition(name)
            if isinstance(check, dict) and check.get("argv"):
                targets.append(list(check["argv"]))
        item("no_ci_test", not ci_runs_test(root, targets, gate_targets),
             "no CI file runs the test gate or the project's test command (comments and previews do not count)")
    # Every declared check must land in a gate or carry an explicit reason, so a
    # project cannot look complete while real checks (its own tests, a harness
    # self-test counted as if it were the project's) sit in no gate at all.
    excused = profile_reasons(profile, "ungated")
    gated = {name for stage in gates.values() if isinstance(stage, list) for name in stage}
    for name in sorted(checks):
        if name in gated:
            continue
        if name in excused:
            waived.append(f"ungated:{name}: {excused[name]}")
        else:
            blockers.append(f"ungated_check: {name} is declared but in no gate; "
                            "put it in the test, build or lint gate it belongs to "
                            "(a harness self-test is not the project's tests), "
                            "or record a reason for it in profile.ungated")
    return blockers, waived


def _split_segments(value):
    """Shell command segments a single CI value runs. Strips one layer of matching
    outer quotes around the whole value (so `run: "go test"` really runs `go test`),
    drops an end-of-line `#` comment outside quotes, and splits on `&&`, `||`, `;`
    and `|` outside quotes. Quotes inside a segment are kept so a target that itself
    contains quotes (e.g. `pytest -k "not slow"`) still matches verbatim. Segments
    whose first word is `echo`, `printf` or `:` are dropped: they only print."""
    v = value.strip()
    if len(v) >= 2 and v[0] in "\"'" and v[-1] == v[0]:
        v = v[1:-1]
    segments, buf, quote, i, n = [], [], None, 0, len(v)
    while i < n:
        c = v[i]
        if quote:
            buf.append(c)
            if c == quote:
                quote = None
            i += 1
        elif c in "\"'":
            quote = c
            buf.append(c)
            i += 1
        elif c == "#" and (not buf or buf[-1].isspace()):  # end-of-line comment
            break
        elif v[i:i + 2] in ("&&", "||"):
            segments.append("".join(buf))
            buf = []
            i += 2
        elif c in ";|":
            segments.append("".join(buf))
            buf = []
            i += 1
        else:
            buf.append(c)
            i += 1
    segments.append("".join(buf))
    out = []
    for seg in (s.strip() for s in segments):
        if seg and seg.split(None, 1)[0] not in ("echo", "printf", ":"):
            out.append(seg)
    return out


def _fold_block(style, lines):
    """A YAML block scalar body as command lines. `|` (literal) keeps each line but
    joins a shell continuation that ends in a backslash; `>` (folded) joins lines at
    the block indent into one command, a blank line breaks, a more-indented line
    stays on its own line."""
    indents = [len(l) - len(l.lstrip()) for l in lines if l.strip()]
    block = min(indents) if indents else 0
    out = []
    if style == ">":
        buf = []
        for line in lines:
            if not line.strip():
                if buf:
                    out.append(" ".join(buf))
                    buf = []
            elif len(line) - len(line.lstrip()) > block:
                if buf:
                    out.append(" ".join(buf))
                    buf = []
                out.append(line.strip())
            else:
                buf.append(line.strip())
        if buf:
            out.append(" ".join(buf))
    else:
        pending = ""
        for line in lines:
            if not line.strip():
                if pending:
                    out.append(pending)
                    pending = ""
                continue
            content = line.strip()
            if content.endswith("\\"):
                pending += content[:-1]
            else:
                out.append(pending + content)
                pending = ""
        if pending:
            out.append(pending)
    return out


def _bracket_open(text):
    """True if a flow sequence `[ ... ]` is still unclosed, ignoring brackets in quotes."""
    depth, quote = 0, None
    for c in text:
        if quote:
            quote = None if c == quote else quote
        elif c in "\"'":
            quote = c
        elif c == "[":
            depth += 1
        elif c == "]":
            depth -= 1
    return depth > 0


def _flow_items(text):
    """Elements of a (possibly multi-line) flow sequence, split on commas outside quotes."""
    inner = text.strip()
    if inner[:1] == "[" and inner[-1:] == "]":
        inner = inner[1:-1]
    items, buf, quote = [], [], None
    for c in inner:
        if quote:
            buf.append(c)
            quote = None if c == quote else quote
        elif c in "\"'":
            quote = c
            buf.append(c)
        elif c == ",":
            items.append("".join(buf))
            buf = []
        else:
            buf.append(c)
    items.append("".join(buf))
    return [s.strip() for s in items if s.strip()]


def _ci_executed(text):
    """Command strings a CI file actually executes, so a command only named, echoed
    as a string, or trailing a comment never counts. Reads GitHub `run:` and GitLab
    `script`/`before_script`/`after_script` values (inline, flow sequence, block
    scalar or list item), joining multi-line forms before splitting; not a full YAML
    parser. The key column is the keyword's own column, so a `- run:` block scalar
    stops before a later `name:` at the step's indentation."""
    indent = lambda line: len(line) - len(line.lstrip())
    key = re.compile(r"^(\s*(?:-\s+)?)(run|script|before_script|after_script)\s*:\s*(.*)$")
    lines = text.splitlines()
    raw, i, n = [], 0, len(lines)

    def block_body(stop):                               # lines indented past the owner's column
        body = []
        nonlocal i
        while i < n and (not lines[i].strip() or indent(lines[i]) > stop):
            body.append(lines[i])
            i += 1
        return body

    while i < n:
        match = key.match(lines[i])
        if not match:
            i += 1
            continue
        base, rest = len(match.group(1)), match.group(3).rstrip()
        i += 1
        if rest[:1] in ("|", ">"):                       # block scalar body
            raw += _fold_block(rest[0], block_body(base))
            continue
        if rest[:1] == "[":                              # flow sequence (one or many lines)
            buf = rest
            while _bracket_open(buf) and i < n:
                buf += "\n" + lines[i]
                i += 1
            raw += _flow_items(buf)
            continue
        if rest and rest[:1] != "#":                     # inline value
            raw.append(rest)
            continue
        while i < n:                                     # list items (may share the key column)
            stripped, ind = lines[i].strip(), indent(lines[i])
            if not stripped:
                i += 1
                continue
            is_dash = stripped == "-" or stripped.startswith("- ")
            if not (ind > base or (ind == base and is_dash)):
                break
            i += 1
            if not is_dash:
                continue
            value = stripped[1:].strip()
            if value[:1] in ("|", ">"):                  # block-scalar list item
                raw += _fold_block(value[0], block_body(ind))
            elif value:
                raw.append(value)
    executed = []
    for line in raw:
        executed += _split_segments(line)
    return executed


def _token_match(ci, want):
    """One CI token satisfies one target token: equal, or the same path basename
    (so a bare `gates.py` target matches `.harness/tools/gates.py` in CI)."""
    return ci == want or ci.endswith("/" + want)


def _runs_sequence(tokens, target, *, gate=False):
    """True if target's tokens appear as a contiguous run in tokens, or wholly
    inside one quoted token (so `bash -c 'go test ./...'` counts)."""
    span = len(target)
    for i in range(len(tokens) - span + 1):
        if all(_token_match(tokens[i + j], target[j]) for j in range(span)):
            if not gate:
                return True
            # argparse accepts unambiguous prefixes, and --args consumes the rest.
            args = ("--a", "--ar", "--arg", "--args")
            preview = ("--p", "--pl", "--pla", "--plan")
            option = next((arg for arg in tokens[i + span:] if arg in args + preview), None)
            if option not in preview:
                return True
    for tok in tokens:
        if " " not in tok and "\t" not in tok:
            continue
        for segment in _split_segments(tok) if gate else [tok]:
            try:
                inner = shlex.split(segment)
            except ValueError:
                continue
            if inner != [tok] and _runs_sequence(inner, target, gate=gate):
                return True
    return False


def ci_runs_test(root, targets, gate_targets=()):
    """True if a CI file really executes one of the target commands. Each target is
    a token list (argv); a CI command segment is matched by contiguous token run, so
    quoted arguments stay intact and a mere substring in a longer word never counts."""
    files = []
    workflows = root / ".github/workflows"
    if workflows.is_dir():
        files += [p for pat in ("*.yml", "*.yaml") for p in workflows.glob(pat) if p.is_file()]
    for extra in (".gitlab-ci.yml", ".gitlab/proveit.yml"):
        if (root / extra).is_file():
            files.append(root / extra)
    for path in files:
        for segment in _ci_executed(path.read_bytes().decode("utf8", "ignore")):
            try:
                tokens = shlex.split(segment)
            except ValueError:
                continue                          # a quote spanning lines: skip this segment
            if (any(_runs_sequence(tokens, target, gate=True) for target in gate_targets)
                    or any(target and _runs_sequence(tokens, target) for target in targets)):
                return True
    return False


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["setup", "init", "sync", "sync-agents", "feature", "status"])
    parser.add_argument("--root", type=Path, default=Path.cwd())
    parser.add_argument("--check", action="store_true", help="read only, exit 1 if writes needed")
    parser.add_argument("--platform", choices=("github", "gitlab", "both"))
    parser.add_argument("--title")
    parser.add_argument("--id")
    args = parser.parse_args()
    if args.action != "feature" and (args.title or args.id):
        parser.error("--title and --id require feature")
    try:
        root = args.root.resolve(strict=True)
        if args.action == "status":
            index = profile_path_for(root).with_name("index.json")
            if not index.is_file():
                raise ValueError(f"no {index.relative_to(root)}; run setup first")
            blockers, waived = completion_report(root)
            for note in waived:
                print("waived:", note)
            for note in blockers:
                print("not complete:", note)
            if not blockers:
                if waived:
                    print(f"complete with {len(waived)} waived check(s): "
                          "every other mechanical readiness check passes")
                else:
                    print("complete: every mechanical readiness check passes")
            return 2 if blockers else 0
        with project_lock(root):
            status = reconcile(root, args)
            if args.action != "setup" or args.check or status:
                return status
            args.check = True
            if reconcile(root, args):
                raise ValueError("setup did not converge; review pending changes")
            return setup_summary(root)
    except (OSError, ValueError, TypeError, AttributeError, subprocess.CalledProcessError) as exc:
        print(f"harness: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
