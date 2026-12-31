"""Maintain one project-owned record per folder spec, with derived acceptance."""
import csv
import json
import re
from pathlib import Path


def items(front, field):
    """Support the template's simple inline lists and PF's indented lists."""
    match = re.search(rf"^{field}:[ \t]*(.*)$", front, re.M)
    if not match:
        return []
    value = match[1].strip()
    if value.startswith("[") and value.endswith("]"):
        return [v.strip().strip("'") for v in next(csv.reader([value[1:-1]], skipinitialspace=True))]
    if not value:
        result = []
        for line in front[match.end():].splitlines()[1:]:
            if not line.strip().startswith("- "):
                break
            result.append(line.strip()[2:].strip("'\u0022"))
        return result
    raise ValueError(f"invalid {field} list")


def seed(front):
    fields = dict(re.findall(r"^(title|risk):[ \t]*(.*)$", front, re.M))
    title = fields.get("title", "").strip()
    return {"behavior": json.loads(title) if title.startswith('"') else title.strip("'"),
            "risk": fields.get("risk", "low").strip("'\u0022"),
            **{name: items(front, name) for name in ("allowed_paths", "required_checks", "dependencies")}}


def validate(record, key, checks, ids):
    for field in ("behavior", "risk"):
        if not isinstance(record.get(field), str) or not record[field].strip():
            raise ValueError(f"{key}: invalid {field}")
    for field in ("dependencies", "allowed_paths", "required_checks"):
        values = record.get(field)
        if not isinstance(values, list) or any(not isinstance(v, str) or not v.strip() for v in values):
            raise ValueError(f"{key}: invalid {field}")
    if any(Path(p).is_absolute() or ".." in Path(p).parts for p in record["allowed_paths"]):
        raise ValueError(f"{key}: paths must be project-relative")
    missing = set(record["required_checks"]) - checks
    if missing:
        raise ValueError(f"{key}: unknown checks {sorted(missing)}")
    if set(record["dependencies"]) - (ids - {key}):
        raise ValueError(f"{key}: invalid dependencies")


def bundle(root, key, item, old, record, text, changes, local, encode, digest):
    def file(name):
        return local(root, f".harness/features/{key}/{name}")

    sections = re.split(r"(?m)^##[ \t]+([^\n]+)\n", text)
    bodies = dict(zip(sections[1::2], sections[2::2]))
    rev = item["revision"]
    outputs = {}
    for name, title in (("requirements.md", "Requirements"), ("testcases.md", "Test cases")):
        body = bodies.get(title, "").strip() or "No entries in the source specification."
        outputs[name] = (f"# {key} · {title} · r{rev}\n\n"
                         f"Generated from [spec.md](../../../{record['spec']}). Edit the source and sync.\n\n"
                         f"{body}\n").encode()
    outputs["dependencies.json"] = encode({k: record[k] for k in ("id", "revision", "dependencies",
                                                                   "required_checks", "allowed_paths")})
    item["documents"] = {}
    for name, raw in outputs.items():
        path = file(name)
        current = path.read_bytes() if path.exists() else None
        if current is None or digest(current) != digest(raw):
            if current is not None and digest(current) != old.get("documents", {}).get(name):
                raise ValueError(f"{path}: preserve manual changes and reconcile with source")
            changes[path] = raw
        item["documents"][name] = digest(raw)

    archive = file("evidence")
    paths = []
    if archive.exists():
        pending = [archive]
        while pending:
            for entry in pending.pop().iterdir():
                relative = entry.relative_to(archive).as_posix()
                file("evidence/" + relative)  # Reject links before descending.
                if entry.is_dir():
                    pending.append(entry)
                elif relative != "README.md" and entry.is_file():
                    paths.append(relative)
    missing = sorted(set(old.get("evidence", [])) - set(paths))
    if missing:
        raise ValueError(f"{key}: restore missing evidence: {missing}")
    item["evidence"] = sorted(paths)

    history = file("history.md")
    previous = history.read_text(encoding="utf8") if history.exists() else f"# {key} · Revision history\n"
    marker = f"## r{rev}"
    if marker not in previous.splitlines():
        if not history.exists() and old.get("documents"):
            raise ValueError(f"{key}: restore deleted history from version control")
        changes[history] = (previous.rstrip() + f"\n\n{marker}\n\n"
                            f"Spec SHA-256: `{item['spec']}`\n\n"
                            f"Acceptance: {', '.join(record['acceptance']) or 'pending'}\n").encode()

    item["authored"] = {}
    for name, body in {
        "plan.md": ("## Scope and dependencies\n\nList affected modules, owners and prerequisites.\n\n"
                    "## Implementation steps\n\n| Requirement | Change | Check | Expected result |\n"
                    "| --- | --- | --- | --- |\n\n## Rollback\n\nRecord the recovery procedure and verification."),
        "decisions.md": "Record the decision, alternatives, reason and affected requirements here.",
        "evidence/README.md": ("Use NN_YYYY-MM-DD_sha.md under rN with the actual test date. Link the case, command, expected and "
                               "actual result. Redact secrets and private data. Earlier runs remain historical."),
    }.items():
        path = file(name)
        if not path.exists():
            if name in old.get("authored", {}):
                raise ValueError(f"{key}: restore deleted {name}")
            changes[path] = f"# {key} · {name.split('.')[0].split('/')[0].title()}\n\n{body}\n".encode()
        item["authored"][name] = digest(changes[path] if path in changes else path.read_bytes())


def reconcile_features(root, specs, index, previous, changes, checks, local, encode, digest):
    base = local(root, ".harness/features")
    if base.exists():
        for entry in base.iterdir():
            if re.fullmatch(r"F-[0-9]{4}", entry.name) and entry.name not in index:
                raise ValueError(f"orphan feature registry entry: {entry.name}")
    edges = {}
    for key, item in index.items():
        path = local(root, f".harness/features/{key}/feature.json")
        spec = specs / key / "spec.md"
        raw = changes[spec] if spec in changes else spec.read_bytes()
        text = raw.decode("utf8").replace("\r\n", "\n")
        defaults = seed(text.partition("\n---\n")[0])
        old = previous.get(key, {})
        identity = {"id": key, "spec": spec.relative_to(root).as_posix()}
        derived = {"revision": item["revision"], "acceptance": item["requirements"]}
        if path.exists():
            record = json.loads(path.read_bytes())
            if not isinstance(record, dict) or any(record.get(k) != v for k, v in identity.items()):
                raise ValueError(f"{key}: invalid feature ID or spec link")
            for field, source in (("revision", "revision"), ("acceptance", "requirements")):
                if record.get(field) not in (derived[field], old.get(source, derived[field])):
                    raise ValueError(f"{key}: edit {field} in the spec")
            original = record.copy()
            record.update(derived)
            for field, prior in old.get("defaults", {}).items():
                if field in defaults and record.get(field) == prior:
                    record[field] = defaults[field]
        else:
            if "registry" in old:
                raise ValueError(f"{key}: restore deleted feature.json")
            original = None
            record = {**identity, **derived, **defaults}
        validate(record, key, checks, index.keys())
        bundle(root, key, item, old, record, text, changes, local, encode, digest)
        edges[key] = record["dependencies"]
        if original != record:
            changes[path] = encode(record)
        item["registry"] = digest(encode(record))
        item["defaults"] = defaults
    while edges:
        ready = {k for k, deps in edges.items() if not set(deps).intersection(edges)}
        if not ready:
            raise ValueError(f"feature dependency cycle: {sorted(edges)}")
        for key in ready:
            del edges[key]
