"""Reserve a numbered evidence note or move a legacy SHA-named note."""
import argparse
from datetime import date
from pathlib import Path
import re


def reserve(folder, day, commit, rename):
    if date.fromisoformat(day).isoformat() != day:
        raise ValueError("expected YYYY-MM-DD")
    if not re.fullmatch("[0-9a-fA-F]{7,64}", commit):
        raise ValueError("expected a hexadecimal commit ID (7–64 characters)")
    if any(p.is_symlink() for p in (folder, *folder.parents)):
        raise ValueError("refusing a symlinked directory")
    source = folder / (commit + ".md")
    if rename and (source.is_symlink() or not source.is_file()):
        raise ValueError(f"missing or unsafe legacy file: {source}")
    folder.mkdir(parents=True, exist_ok=True)
    numbers = [int(m[1]) for p in folder.iterdir() if (m := re.match(r"^([0-9]+)_", p.name))]
    number = max(numbers, default=0) + 1
    target = folder / f"{number:02d}_{day}_{commit.lower()}.md"
    with target.open("xb") as out:
        if not rename:
            out.write(f"# Evidence · {day} · {commit.lower()}\n\n".encode())
    if rename:
        try:
            source.replace(target)
        except OSError:
            target.unlink(missing_ok=True)
            raise
    return target


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("day", help="actual test date, YYYY-MM-DD")
    parser.add_argument("commit")
    parser.add_argument("--rename", action="store_true", help="move an existing COMMIT.md")
    args = parser.parse_args()
    try:
        print(reserve(args.folder, args.day, args.commit, args.rename))
    except (OSError, ValueError) as exc:
        parser.error(str(exc))
