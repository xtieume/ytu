"""Refresh project-specific handoffs without replacing authored instructions."""
START = b"<!-- harness:begin -->"
END = b"<!-- harness:end -->"


def sync_agents(root, kind, entries, routes, templates, profile, mapping, old, result, changes, digest):
    managed = result.setdefault("agent_blocks", {})
    languages = ", ".join(sorted({m["language"] for m in mapping["modules"]})) or "unconfigured"
    gates = ", ".join(sorted(profile.get("gates", {}))) or "unconfigured"
    for key, (path, raw) in entries.items():
        rel = path.relative_to(root).as_posix()
        previous = old.get("agent_blocks", {}).get(rel)
        if raw.count(START) != raw.count(END) or raw.count(START) > 1:
            raise ValueError(f"conflicting instruction markers: {rel}")
        before, found, rest = raw.partition(START)
        if found:
            body, closed, after = rest.partition(END)
            if not closed or digest(START + body + END) != previous:
                raise ValueError(f"preserve manual edits in generated block: {rel}")
        else:
            if previous:
                raise ValueError(f"restore missing instruction block: {rel}")
            after = b""
            before += b"\n\n"
        if not before.strip() and not after.strip():
            raise ValueError(f"empty instruction source: {rel}")
        roles = ", ".join(role for role, target in routes.items() if target == key)
        scope = roles or "project-specific (follow the source scope)"
        instruction = ("Use the linked feature revision and record the outcome before handoff."
                       if kind == "skills" else "Apply this rule within its declared scope.")
        block = START + (f"\n### Project workflow\n\nRole: {scope}. {instruction}\n\n"
                         f"Provider: {mapping['platform']}. Languages: {languages}. "
                         f"Configured gates: {gates}.\n"
                         "Read `.harness/workflow.md` for sequencing and `.harness/profile.json` "
                         "for commands. Preserve project-specific requirements.\n").encode() + END
        for role in ("implement-feature", "verify-feature"):
            if kind != "skills" or routes.get(role) != key:
                continue
            procedure = templates[role].split("\n---\n", 1)[-1].strip().encode()
            if START in procedure or END in procedure:
                raise ValueError(f"nested instruction markers: {rel}")
            block = block[:-len(END)] + b"\n" + procedure + b"\n" + END
            break  # Implementation already includes the verification procedure.
        updated = before + block + (after if found else b"\n")
        managed[rel] = digest(block)
        if digest(updated) != digest(raw):
            changes[path] = updated
            entries[key] = (path, updated)
