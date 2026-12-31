"""Discover project instructions and fill missing lifecycle roles."""
import json
from pathlib import Path
import re
import runpy

profile_path_for = runpy.run_path(str(Path(__file__).with_name("gates.py")))["profile_path_for"]


def sources(root, kind, pattern):
    entries = {}
    for host in (".claude", ".agents"):
        directory = root / host / kind
        if directory.is_symlink() or directory.parent.is_symlink():
            continue
        for path in sorted(directory.glob(pattern)):
            if path.is_symlink() or path.parent.is_symlink() or not path.is_file():
                continue
            key = path.parent.name if kind == "skills" else path.stem
            entries.setdefault(key, (path, path.read_bytes()))
    return entries


def template(root, key, local, changes):
    path = local(root, f".harness/tools/templates/{key}.md")
    return (changes[path] if path in changes else path.read_bytes()).decode("utf8").replace("\r\n", "\n")


def parse_stage(key, text):
    try:
        trigger = text.split("\ndescription: ", 1)[1].splitlines()[0].rstrip(".")
        action, tail = text.split("\n## Procedure\n", 1)[1].split("\n## Handoff\n", 1)
        output, failure = tail.split("\n## On failure\n", 1)
    except (IndexError, ValueError) as exc:
        raise ValueError(f"invalid stage template: {key}") from exc
    return key, trigger, action.strip(), output.strip(), failure.strip()


def implementation(root, profile, mapping, local, changes):
    """Keep the shared workflow intact. Render only the project-specific slots."""
    import shlex
    text = template(root, "implement-feature", local, changes)
    adapter = local(root, ".harness/verify.sh")
    script = changes[adapter] if adapter in changes else adapter.read_bytes()
    settings = [f"Base branch: {profile.get('branches', {}).get('base', 'main')}. Provider: {mapping['platform']}."]
    for module in mapping["modules"]:
        settings.append(f"- {module['language']} in {module['cwd']} ({module['manifest']})")
    for name, check in profile.get("checks", {}).items():
        settings.append(f"- {name} in {check.get('cwd', '.')}: {shlex.join(check.get('argv', []))}")
    if not profile.get("checks"):
        settings.append("- No checks configured. Bind real tests before reporting verification.")
    notes = local(root, ".harness/implementation.md")
    if notes.is_file():
        settings.extend(["", notes.read_text(encoding="utf8").strip()])
    default = (profile.get("verification", {}).get("adapter") == ".harness/verify.sh"
               and b"GOALRUN_TOKEN" in script and b"GOALRUN_RUN" in script)
    for key in ("default", "proof", "custom-default", "custom-proof", "github", "gitlab"):
        keep = (mapping["platform"] in (key, "both") if key in ("github", "gitlab")
                else default != key.startswith("custom-"))
        text = re.sub(rf"<!-- {key}:start -->\n(.*?)<!-- {key}:end -->",
                      lambda match: match[1].rstrip() if keep else "", text, flags=re.S)
    return text.replace("{{PROJECT}}", "\n".join(settings))



def catalog(root, changes, local, digest, old, mapping):
    sync_agents = runpy.run_path(str(Path(__file__).with_name("sync_agents.py")))["sync_agents"]
    definitions = runpy.run_path(str(Path(__file__).with_name("lifecycle.py")))
    templates = {"skills": {}, "rules": {}}
    for key, source in definitions["TEMPLATES"].items():
        templates[source.split("/")[0]][key] = template(root, key, local, changes)
    config = local(root, ".harness/bindings.json")
    bindings = json.loads(config.read_bytes()) if config.exists() else {}
    if not isinstance(bindings, dict) or bindings.keys() - templates.keys():
        raise ValueError("bindings.json accepts only skills and rules")
    if not config.exists() and old.get("bindings"):
        raise ValueError("restore missing .harness/bindings.json")
    result = {"bindings": bindings, "workflow": {}, "scaffolds": {}}
    lines = ["# Project workflow", "", "Use the current feature revision and matching path rules. "
             "Check profile commands in their declared module before running them. "
             "Fixes return to verification and review. Release requires separate authorization. "
             "Run maintenance whenever project inputs change.", "",
             f"Provider: {mapping['platform']}. See [profile](profile.json).", "", "## Modules", ""]
    profile_path = profile_path_for(root)
    profile = json.loads(changes[profile_path] if profile_path in changes else profile_path.read_bytes())
    for module in mapping["modules"]:
        lines.append(f"- {module['language']} in `{module['cwd']}` via `{module['manifest']}`")
    if not mapping["modules"]:
        if profile.get("checks") or profile.get("gates"):
            lines.append("No module auto-detected; verification uses the configured checks below.")
        else:
            lines.append("No module detected. Configure a runner before claiming verification.")
    templates["skills"]["implement-feature"] = implementation(root, profile, mapping, local, changes)
    lines.extend(["", "## Check plan", "", "Preview a configured stage with "
                  "`python3 -I .harness/tools/gates.py STAGE --plan`. Run each applicable check "
                  "from its declared working directory. A plan alone is not evidence.", ""])
    for stage, checks in sorted(profile.get("gates", {}).items()):
        lines.append(f"- `{stage}` — " + ", ".join(f"`{name}`" for name in checks))
    lines.append(f"- `verify` — `{profile.get('verification', {}).get('adapter', 'configure adapter before verification')}`")
    for kind, pattern in (("rules", "*.md"), ("skills", "*/SKILL.md")):
        entries = sources(root, kind, pattern)
        overrides = bindings.get(kind, {})
        if kind == "skills" and isinstance(overrides, dict):
            overrides = dict(overrides)
            legacy = "create-feature"
            role = "define-feature"
            if legacy in overrides:
                if role in overrides and overrides[role] != overrides[legacy]:
                    raise ValueError("conflicting feature specification bindings")
                overrides[role] = overrides.pop(legacy)
            if legacy in entries and legacy not in overrides.values():
                path, raw = entries[legacy]
                rel = path.relative_to(root).as_posix()
                if old.get("scaffolds", {}).get(rel) == digest(raw):
                    # Only retire an unchanged generated source, never authored material.
                    del entries[legacy]
                    changes[path] = None
                elif role not in entries:
                    overrides.setdefault(role, legacy)
        if not isinstance(overrides, dict) or overrides.keys() - templates[kind].keys():
            raise ValueError(f"unknown {kind} role in bindings.json")
        host = ".claude" if any(p.relative_to(root).parts[0] == ".claude" for p, _ in entries.values()) else ".agents"
        routes = result["workflow"][kind] = {}
        lines.extend(["", "## " + kind.title(), ""])
        for role, text in templates[kind].items():
            key = overrides.get(role, role)
            if not isinstance(key, str) or not re.fullmatch(r"[A-Za-z0-9_.-]+", key):
                raise ValueError(f"invalid binding for {role}")
            if key not in entries:
                if key != role or key in old.get(kind, {}):
                    raise ValueError(f"restore missing {kind} source: {key}")
                name = key + (".md" if kind == "rules" else "/SKILL.md")
                path = local(root, f"{host}/{kind}/{name}")
                if path.exists():
                    raise ValueError(f"occupied instruction path: {path}")
                entries[key] = (path, text.encode())
                changes[path] = text.encode()
            path, raw = entries[key]
            rel = path.relative_to(root).as_posix()
            if not raw.strip():
                raise ValueError(f"empty {kind} source: {key}")
            if key == role and (path in changes or digest(raw) == old.get("scaffolds", {}).get(rel)):
                if digest(raw) != digest(text.encode()):
                    changes[path] = raw = text.encode()
                    entries[key] = (path, raw)
                result["scaffolds"][rel] = digest(raw)
            routes[role] = key
            lines.append(f"- {role} · [{key}](../{rel})")
        extra = sorted(set(entries) - set(routes.values()))
        if extra:
            lines.extend(["", "Additional project instructions (apply by scope)", ""])
            for key in extra:
                rel = entries[key][0].relative_to(root).as_posix()
                lines.append(f"- [{key}](../{rel})")
        # Project-owned instructions get a bounded handoff. Generated
        # defaults are refreshed as whole files while their hashes match.
        custom = {k: pair for k, pair in entries.items()
                  if pair[0].relative_to(root).as_posix() not in result["scaffolds"]}
        sync_agents(root, kind, custom, routes, templates[kind], profile, mapping, old, result, changes, digest)
        entries.update(custom)
        result[kind] = {}
        for key, (path, raw) in entries.items():
            front = raw.decode("utf8").replace("\r\n", "\n").partition("\n---\n")[0]
            description = re.search(r"^description: (.+)$", front, re.M)
            patterns = re.findall(r"""^  - ["']?([^"'\n]+)["']?$""", front.partition("paths:")[2], re.M)
            result[kind][key] = {"path": path.relative_to(root).as_posix(),
                                 "description": description[1] if description else key,
                                 "paths": patterns, "sha256": digest(raw)}
    lines.extend(["", "## Stage contracts", "",
                  "For feature requests start with implement-feature. Follow the bound sources above.",
                  "Project approval and publication rules take precedence.", ""])
    lines.extend(f"- {role}: {key}" for role, key in result["workflow"]["skills"].items())
    stages = [parse_stage(key, text) for key, text in templates["skills"].items()]
    lines.extend(["", template(root, "workflow", local, changes).strip(), ""])
    lines.extend(["", "## Review policy", "",
                  "Use `code-review-expert` when available, alongside any required project reviewer. "
                  "If unavailable, use the checklist below and identify the actual review method. "
                  "Never substitute a local checklist for mandatory independent approval.",
                  "", next(action for role, _, action, _, _ in stages if role == "review-code")])
    for role, trigger, action, output, failure in stages:
        name = result["workflow"]["skills"][role]
        source = result["skills"][name]["path"]
        lines.extend(["", f"### {role} · {trigger}", "", f"Follow [{name}](../{source})."])
        if source in result["scaffolds"]:
            lines.extend(["", f"Deliver: {output}", "", failure])
    guide = local(root, ".harness/workflow.md")
    raw = ("\n".join(lines) + "\n").encode()
    if not guide.exists() or digest(guide.read_bytes()) != digest(raw):
        if guide.exists() and digest(guide.read_bytes()) != old.get("workflow_sha256"):
            raise ValueError("preserve and reconcile manual workflow.md edits")
        changes[guide] = raw
    result["workflow_sha256"] = digest(raw)
    return result


def coexist_catalog(root, folder, changes, local, digest, old, followups):
    """Inventory native roles and document gaps entirely inside Proveit's directory."""
    roles = runpy.run_path(str(Path(__file__).with_name("lifecycle.py")))["TEMPLATES"]
    lines = [
        "# Proveit alongside the project harness", "",
        ("Follow the [native profile](../profile.json) for project policy."
         if local(root, ".harness/profile.json").is_file()
         else "Follow the project's own rules and skills for project policy."),
        "Configure verification commands in [Proveit's profile](profile.json).", "",
        f"Preview the test gate with `./{folder}/harness gate test --plan`.",
        f"Run `./{folder}/harness gate test` and record a deliberate failure and a pass.",
        f"Check readiness with `./{folder}/harness status`.", "",
    ]
    result = {}
    for kind, pattern in (("rules", "*.md"), ("skills", "*/SKILL.md")):
        entries = sources(root, kind, pattern)
        result[kind] = {}
        lines.extend([f"## Project {kind}", ""])
        for key, (path, raw) in entries.items():
            rel = path.relative_to(root).as_posix()
            result[kind][key] = {"path": rel, "sha256": digest(raw)}
            lines.append(f"- [{key}](../../{rel})")
        gaps = sorted(role for role, template in roles.items()
                      if template.startswith(kind + "/") and role not in entries)
        if gaps:
            lines.extend(["", "Roles to map to existing sources if applicable", ""])
            lines.extend(f"- {role}" for role in gaps)
        lines.append("")
    lines.extend(["## Agent follow-up", ""])
    lines.extend(f"- {task}" for task in followups)
    path = local(root, f"{folder}/workflow.md")
    raw = ("\n".join(lines) + "\n").encode()
    current = digest(path.read_bytes()) if path.exists() else None
    if current != digest(raw):
        if current is not None and current != old.get("workflow_sha256"):
            raise ValueError(f"preserve and reconcile manual edits: {path}")
        changes[path] = raw
    result["workflow_sha256"] = digest(raw)
    return result
