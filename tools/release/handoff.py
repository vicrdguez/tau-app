"""Carry verified release file digests as Actions outputs, separate from the bytes."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import stat
import sys

from decide import Rejected, decode, encode, require
from publish import artifact_names, verify_files


def producer_names():
    plan = decode(os.environ.get("RELEASE_IDENTITY", ""), "RELEASE_IDENTITY")
    require(isinstance(plan, dict), "missing release plan")
    android = {plan["apk_name"]}
    return {"desktop": artifact_names(plan) - android, "android": android}


def hash_files(directory, names):
    require({path.name for path in directory.iterdir()} == names,
            f"incorrect verified artifact inventory in {directory}")
    digests = {}
    for name in sorted(names):
        path = directory / name
        info = path.lstat()
        require(stat.S_ISREG(info.st_mode) and info.st_size, f"{name} must be a nonempty regular file")
        with path.open("rb") as file:
            digest = hashlib.sha256()
            for block in iter(lambda: file.read(1024 * 1024), b""):
                digest.update(block)
        digests[name] = digest.hexdigest()
    return digests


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
            verify_files(args.directory, read_digests("desktop", names["desktop"]))
            return 0
        if args.command == "hash":
            digests = hash_files(args.directory, names[args.platform])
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
