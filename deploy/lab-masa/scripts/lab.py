import argparse
import os
import subprocess
import sys
from pathlib import Path

from bundle import build


def main():
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    b = commands.add_parser("build")
    source = b.add_mutually_exclusive_group()
    source.add_argument("--commit")
    source.add_argument("--worktree", action="store_true")
    b.add_argument("--platform", choices=["linux/amd64", "linux/arm64"], required=True)
    b.add_argument("--bundle", type=Path, required=True)
    for name in ("deploy", "backup", "reset", "doctor", "start-runner", "smoke", "provision"):
        p = commands.add_parser(name)
        p.add_argument("--config", type=Path, required=True)
        if name in ("deploy", "start-runner"):
            p.add_argument("--bundle", type=Path, required=True)
            p.add_argument("--manifest-sha256", required=True)
        if name == "deploy":
            p.add_argument("--empty", action="store_true")
        if name == "reset":
            for key in ("environment", "database", "confirm"):
                p.add_argument("--"+key, required=True)
        if name == "doctor":
            p.add_argument("--json", action="store_true")
        if name == "smoke":
            for key in ("workspace", "site", "operator"):
                p.add_argument("--"+key, required=True)
            p.add_argument("--confirm-write", required=True, action="store_true")
        if name == "provision":
            p.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    if args.command == "build":
        return build(args)
    from operations import execute
    return execute(args)


if __name__ == "__main__":
    os.umask(0o077)
    try:
        sys.exit(main())
    except subprocess.CalledProcessError as error:
        print("command failed:", Path(error.cmd[0]).name, error.returncode, file=sys.stderr)
        sys.exit(2)
    except Exception as error:
        print(str(error) if type(error) is ValueError else type(error).__name__, file=sys.stderr)
        sys.exit(2)
