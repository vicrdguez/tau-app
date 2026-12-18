"""Carry verified release file digests as Actions outputs, separate from the bytes."""
import argparse
import os
from pathlib import Path
import re
import sys

import artifacts
from decide import Rejected, decode, encode, require


def producer_names():
    plan = decode(os.environ.get("RELEASE_IDENTITY", ""), "RELEASE_IDENTITY")
    require(isinstance(plan, dict), "missing release plan")
    android = {plan["apk_name"]}
    return {"desktop": artifacts.artifact_names(plan) - android, "android": android}


def read_digests(platform, names):
    var = f"{platform.upper()}_SHA256"
    result = decode(os.environ.get(var, ""), var)
    require(isinstance(result, dict) and result.keys() == names, f"incorrect artifact inventory in {var}")
    require(all(isinstance(value, str) and re.fullmatch(r"[0-9a-f]{64}", value) for value in result.values()),
            f"{var} requires lowercase SHA-256 digests")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    hashing = commands.add_parser("hash")
    hashing.add_argument("platform", choices=("desktop", "android"))
    hashing.add_argument("directory", type=Path)
    check = commands.add_parser("check-desktop")
    check.add_argument("directory", type=Path)
    commands.add_parser("combine")
    args = parser.parse_args()
    try:
        names = producer_names()
        if args.command == "check-desktop":
            artifacts.verify_files(args.directory, read_digests("desktop", names["desktop"]))
            return 0
        if args.command == "hash":
            digests = artifacts.hash_files(args.directory, names[args.platform])
        else:
            digests = {name: digest for platform, files in names.items()
                       for name, digest in read_digests(platform, files).items()}
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            output.write(f"sha256={encode(digests)}\n")
    except (Rejected, OSError, KeyError, TypeError) as error:
        print(f"release handoff: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
