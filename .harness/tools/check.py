"""Run a trusted project command with a fresh JUnit XML or go test -json result."""
import argparse
import os
import signal
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET


def junit(path):
    for row in ET.parse(path).iter("testcase"):
        state = next((tag for tag in ("error", "failure", "skipped")
                      if row.find(tag) is not None), "pass")
        yield row.get("name"), state


def run_case(argv, timeout):
    with subprocess.Popen(argv, stdout=subprocess.PIPE, text=True,
                          start_new_session=os.name == "posix") as proc:
        try:
            stdout, _ = proc.communicate(timeout=timeout)
        except (subprocess.TimeoutExpired, KeyboardInterrupt):
            if os.name == "posix":
                try:
                    os.killpg(proc.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
            elif os.name == "nt":
                try:
                    subprocess.run(["taskkill", "/PID", str(proc.pid), "/T", "/F"],
                                   capture_output=True, timeout=5)
                except (OSError, subprocess.TimeoutExpired):
                    pass
            proc.kill()
            raise
        return subprocess.CompletedProcess(argv, proc.returncode, stdout)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--case", required=True)
    p.add_argument("--format", choices=("junit", "go"), default="junit")
    p.add_argument("--timeout", type=int, default=120)
    p.add_argument("command", nargs=argparse.REMAINDER)
    args = p.parse_args()
    argv = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not argv or (args.format == "junit" and "{report}" not in " ".join(argv)):
        p.error("supply a command after -- and a fresh {report} path for JUnit")
    with tempfile.TemporaryDirectory() as tmp:
        report = Path(tmp) / "result.xml"
        try:
            result = run_case([arg.replace("{report}", str(report)) for arg in argv], args.timeout)
            if args.format == "go":
                events = [json.loads(line) for line in result.stdout.splitlines()]
                rows = [(e["Test"], e["Action"]) for e in events if "Test" in e
                        and e["Action"] in ("pass", "fail", "skip")]
            else:
                rows = list(junit(report))
        except subprocess.TimeoutExpired:
            print("timeout", file=sys.stderr)
            return 2
        except (OSError, ValueError, ET.ParseError) as exc:
            print("runner or report error:", exc, file=sys.stderr)
            return 2
        if result.stdout:
            print(result.stdout, end="")
        states = [status for name, status in rows if name == args.case]
        print(f"{len(rows)} tests reported; {args.case}: {states}")
        if len(states) != 1 or states[0] in ("error", "skip", "skipped"):
            return 2
        if states[0] in ("failure", "fail"):
            print("target case failed", file=sys.stderr)
            return 1
        return 0 if result.returncode == 0 and all(status == "pass" for _, status in rows) else 2


if __name__ == "__main__":
    sys.exit(main())
