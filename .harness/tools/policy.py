"""Defaults and structural checks for opt-in project profiles."""
from copy import deepcopy
import json
import runpy
import re
import hashlib
from pathlib import Path
from urllib.parse import unquote, urlsplit

profile_path_for = runpy.run_path(str(Path(__file__).with_name("gates.py")))["profile_path_for"]

DEFAULTS = {
    "packages": {
        "goalrun": {
            "scripts_sha256": "b12c3cf50f49fb8690d7419ff9bf4ff74b8b17fb411b2210d91b78aa8f1909e7",
            "version": "2.1.5",
            "repo": "https://github.com/xtieume/proveit.git",
            "path": ".agents/skills/goalrun",
            "commit": "3b2d581e8e106b887f2970cfe6b780589350e4c4",
            "plugin_glob": ".codex/plugins/cache/*/proveit/{version}/.agents/skills/goalrun/scripts/goalrun.py"
        },
        "code_review_expert": {
            "repo": "https://github.com/sanyuan0704/sanyuan-skills.git",
            "path": "skills/code-review-expert",
            "commit": "08b6572ef108f22d4e8a3ecf9182a4bbef097744",
            "version": "08b6572ef108f22d4e8a3ecf9182a4bbef097744"
        }
    },
    "schema": 2, "discovery": "auto", "discovery_ignore": [],
    "project": {"name": "", "components": []},
    "branches": {"base": "main", "protected": ["main"]},
    "product_paths": [],
    "specs": {"dir": "docs/specs", "template": "docs/specs/_template.md", "registry": ".harness/features"},
    "cases": {"dimensions": ["State", "Input", "Display", "Integration"], "categories": ["Positive", "Negative", "Boundary"]},
    "tests": {"roots": ["tests"]},
    "checks": {},
    "verification": {"adapter": ".harness/verify.sh"},
    "evidence": {
        "required": ["revision", "command", "result"],
        "ui": {"argv": [], "screens": [], "timeout": 120, "baseline_dir": ""},
    },
    "review": {"required": True},
    "gates": {},
    "ci_areas": {"always": [".harness/**", "scripts/harness", ".github/workflows/**", ".gitlab-ci.yml"]},
    "ci": {"platform": "auto", "systems": []},
    "release": {},
    "guard": {"protected_files": [".harness/profile.json", "scripts/harness", ".githooks/**",
                                  ".github/workflows/**", ".gitlab-ci.yml", ".gitlab/**"]},
    "entry_limits": {"AGENTS.md": 200, "CLAUDE.md": 200},
    "skill_lint": {"enabled": False, "max_lines": 500},
    "dependencies": {},
    "automation": {"sync_before_delivery": True}
}


def shape(value):
    if isinstance(value, dict):
        return {"type": "object", "required": list(value), "properties": {k:shape(v) for k,v in value.items()}}
    if isinstance(value, list):
        return {"type":"array", "items":{"type":"string"}}
    return {"type": {str:"string", bool:"boolean", int:"integer"}[type(value)]}


def schema():
    result = shape(DEFAULTS)
    result["properties"]["schema"]["const"] = 2
    result["properties"]["discovery_ignore"]["items"]["pattern"] = r"\S"
    result["properties"]["evidence"]["properties"]["ui"]["properties"]["timeout"]["minimum"] = 1
    check = shape({"argv": [], "cwd": ".", "timeout": 300})
    check["properties"]["timeout"]["minimum"] = 1
    check["properties"]["argv"]["minItems"] = 1
    result["properties"]["checks"]["additionalProperties"] = check
    for key in ("dependencies", "ci_areas", "gates"):
        result["properties"][key]["additionalProperties"] = shape([])
    # Limits are keyed by path. Projects may opt out with an empty object.
    result["properties"]["entry_limits"] = {"type": "object",
                                             "additionalProperties": {"type": "integer", "minimum": 1}}
    result["properties"]["skill_lint"]["properties"]["max_lines"]["minimum"] = 1
    return result


def validate(value, rule, label):
    kind = rule["type"]
    if type(value) is not dict(object=dict, array=list, string=str, integer=int, boolean=bool)[kind]:
        raise ValueError(f"{label}: expected {kind}")
    if "const" in rule and value != rule["const"]:
        raise ValueError(f"{label}: expected {rule['const']}")
    if kind == "object":
        for key in rule.get("required", []):
            if key not in value:
                raise ValueError(f"{label}: missing {key}")
        for key, child in value.items():
            sub = rule.get("properties", {}).get(key, rule.get("additionalProperties"))
            if sub:
                validate(child, sub, label+"."+key)
    if kind == "array":
        if len(value) < rule.get("minItems", 0):
            raise ValueError(f"{label}: too few entries")
        for item in value:
            validate(item, rule["items"], label)
    if kind == "integer" and value < rule.get("minimum", 0):
        raise ValueError(f"{label}: below minimum")


def prepare(profile, platform, modules, old):
    if profile.get("schema") not in (1, 2):
        raise ValueError("unsupported profile schema")
    profile = deepcopy(profile)
    packages = profile.setdefault("packages", {})
    if not isinstance(packages, dict):
        raise ValueError("profile.packages: expected object")
    if profile["schema"] == 1:
        profile = {**deepcopy(DEFAULTS), **profile, "schema": 2}
    for name, default in DEFAULTS["packages"].items():
        if name in profile:
            if name in packages and packages[name] != profile[name]:
                raise ValueError(f"conflicting {name} and packages.{name}")
            packages[name] = profile.pop(name)
        pin = packages.setdefault(name, default.copy())
        if not isinstance(pin, dict):
            raise ValueError(f"profile.packages.{name}: expected object")
        if name == "code_review_expert":
            pin.setdefault("version", pin.get("commit"))
        elif "scripts_sha256" not in pin:
            if pin.get("commit") == default["commit"]:
                pin["scripts_sha256"] = default["scripts_sha256"]
            elif pin.get("commit") == "fee3b7cb5291e1c8cbd56ee88417ca0ad012ae4e":
                # Existing 2.1.2 projects retain the digest of their pinned scripts.
                pin["scripts_sha256"] = "7e3335d2778d061b0d955bec5a36c9e42546b39fc27601c29af0e1fb1a2d8b9d"
    profile.setdefault("discovery_ignore", [])
    evidence = profile.get("evidence")
    if isinstance(evidence, dict):
        ui = evidence.setdefault("ui", {})
        if isinstance(ui, dict):
            evidence["ui"] = {**deepcopy(DEFAULTS["evidence"]["ui"]), **ui}
    lint = profile.get("skill_lint")
    if isinstance(lint, dict):
        lint.setdefault("max_lines", DEFAULTS["skill_lint"]["max_lines"])
    validate(profile, schema(), "profile")
    if any(not pattern.strip() for pattern in profile["discovery_ignore"]):
        raise ValueError("profile.discovery_ignore: empty pattern")
    if not re.fullmatch("[0-9a-f]{64}", packages["goalrun"]["scripts_sha256"]):
        raise ValueError("invalid packages.goalrun.scripts_sha256")
    for name in DEFAULTS["packages"]:
        pin = packages[name]
        path = Path(pin["path"])
        if (not re.fullmatch("[0-9a-f]{40}", pin["commit"]) or not pin["version"].strip()
                or not pin["repo"].strip() or path.is_absolute() or ".." in path.parts or not path.parts):
            raise ValueError(f"invalid {name} dependency pin")
    if profile["ci"]["platform"] in ("auto", old.get("platform")):
        profile["ci"]["platform"] = platform
    if profile["ci"]["platform"] != platform:
        raise ValueError("profile CI platform differs from installed provider")
    if profile["specs"] != DEFAULTS["specs"]:
        raise ValueError("unsupported spec layout")
    if not profile["project"]["components"]:
        profile["project"]["components"] = sorted({m["cwd"] for m in modules})
    checks = profile["checks"]
    # Track the test selection independently of who owns each command.
    previous = old.get("generated_test_gate", list(old.get("generated_checks", {})))
    generated_test_gate = None
    if previous and profile["gates"].get("test") == previous:
        profile["gates"].pop("test")
    if "test" not in profile["gates"] and checks:
        selected = [name for name in checks if any(name.startswith(m["cwd"]+"/"+m["manifest"]+":") for m in modules)]
        if selected:
            generated_test_gate = sorted(selected)
            profile["gates"]["test"] = generated_test_gate
    known = checks.keys() | profile.get("verification", {}).get("runners", {}).keys()
    for stage, names in profile["gates"].items():
        if not names or set(names) - known:
            raise ValueError(f"{stage}: empty or unknown checks")
    for stage in profile["release"].values():
        if stage not in profile["gates"]:
            raise ValueError(f"unknown release stage {stage}")
    areas = profile["ci_areas"]
    for key, targets in profile["dependencies"].items():
        if key not in areas or set(targets)-areas.keys():
            raise ValueError(f"unknown dependency {key}")
    for name, check in checks.items():
        if set(check.get("areas", []))-areas.keys():
            raise ValueError(f"{name}: unknown area")
    return profile, generated_test_gate


def metadata_text(front, key):
    """Read the plain, quoted and block text used in skill front matter."""
    matches = list(re.finditer(rf"^{key}:[ \t]*(.*)$", front, re.M))
    if len(matches) != 1:
        return ""
    match = matches[0]
    raw = match[1].strip()
    if raw.startswith(('"', "'")):
        quoted = re.fullmatch(r"""("(?:(?:\\.)|[^"\\])*"|'(?:''|[^'])*')(?:[ \t]+#.*)?""", raw)
        return quoted[1][1:-1].strip() if quoted else ""
    raw = re.split(r"(?:^|[ \t]+)#", raw, maxsplit=1)[0].strip()
    if re.fullmatch(r"[>|][-+1-9]{0,2}", raw):
        return re.match(r"(?:\n[ \t]+[^\n]*)*", front[match.end():])[0].strip()
    if raw.startswith(("[", "{")) or raw.lower() in ("null", "~", "true", "false"):
        return ""
    return raw


def lint_instructions(root, profile, catalog, changes, local, visible_lines):
    """Check project entry files and effective skill sources before publishing."""
    settings = profile.get("skill_lint", DEFAULTS["skill_lint"])
    if isinstance(settings, dict):
        settings = {**DEFAULTS["skill_lint"], **settings}
    rules = schema()["properties"]
    limits = profile.get("entry_limits", {})
    validate(limits, rules["entry_limits"], "profile.entry_limits")
    validate(settings, rules["skill_lint"], "profile.skill_lint")

    def read(path):
        raw = changes.get(path) if path in changes else path.read_bytes() if path.is_file() else None
        return raw.decode("utf8").replace("\r\n", "\n") if raw is not None else None

    def limit(name, raw, maximum):
        count = len(raw.splitlines())
        if count > maximum:
            raise ValueError(f"{name}: {count} lines exceeds limit {maximum}")

    for name, maximum in limits.items():
        raw = read(local(root, name))
        if raw is not None:
            limit(name, raw, maximum)
    if not settings["enabled"]:
        return
    for skill in catalog.values():
        name = skill["path"]
        path = local(root, name)
        raw = read(path)
        limit(name, raw, settings["max_lines"])
        front, sep, body = raw.partition("\n---\n")
        authored = re.sub(r"<!-- harness:begin -->.*?<!-- harness:end -->", "", body, flags=re.S)
        authored = re.sub(r"<!--.*?-->", "", authored, flags=re.S)
        if (not sep or not front.startswith("---\n") or metadata_text(front, "name") != path.parent.name
                or not metadata_text(front, "description") or not authored.strip()):
            raise ValueError(f"{name}: expected matching name, description and skill body")
        visible = "\n".join(visible_lines(body, include_definitions=True))
        links = re.findall(r"!?\[[^]\n]*\]\((<[^>\n]+>|[^\s)]+)", visible)
        links.extend(re.findall(r"^ {0,3}\[[^]\n]+\]:[ \t]*(?:\n[ \t]*)?(<[^>\n]+>|[^\s]+)",
                                visible, re.M))
        for link in links:
            url = urlsplit(link.strip("<>"))
            if url.scheme or url.netloc or not url.path or url.path.startswith("/"):
                continue
            target = (path.parent / unquote(url.path)).resolve()
            if not target.is_relative_to(root) or (
                    changes[target] is None if target in changes else not target.exists()):
                raise ValueError(f"{name}: broken local link {link}")


def verify_checkout(name, checkout):
    """Check a local dependency without executing its code or fetching a remote."""
    import subprocess
    pin = json.loads(profile_path_for(Path.cwd()).read_bytes())["packages"][name]
    root = Path(checkout).resolve(strict=True)

    def git(*args):
        return subprocess.check_output(["git", "-C", str(root), *args], text=True).strip()

    folder = (root / pin["path"]).resolve(strict=True)
    if (not folder.is_relative_to(root) or not (folder / "SKILL.md").is_file()
            or git("rev-parse", "HEAD") != pin["commit"]
            or git("status", "--porcelain", "--untracked-files=all", "--", pin["path"])):
        raise ValueError(f"{name}: expected clean checkout at {pin['commit']}")
    if name == "goalrun":
        manifest = json.loads(git("show", "HEAD:.claude-plugin/plugin.json"))
        if manifest["version"] != pin["version"]:
            raise ValueError("goalrun: inconsistent version and commit")
    return folder


def check_engine(filename):
    pin = json.loads(profile_path_for(Path.cwd()).read_bytes())["packages"]["goalrun"]
    engine = Path(filename).resolve(strict=True)
    digest = hashlib.sha256()
    for script in sorted(engine.parent.glob("*.py")):
        digest.update(script.name.encode() + b"\0" + script.read_bytes().replace(b"\r\n", b"\n") + b"\0")
    if engine.name != "goalrun.py" or digest.hexdigest() != pin["scripts_sha256"]:
        raise SystemExit("Goalrun source differs from pinned scripts")


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser()
    parser.add_argument("name", choices=("goalrun", "code_review_expert", "engine"))
    parser.add_argument("checkout")
    args = parser.parse_args()
    if args.name == "engine":
        check_engine(args.checkout)
    else:
        print(verify_checkout(args.name, args.checkout))
