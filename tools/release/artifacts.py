"""Name and inspect local release artifacts without publication state."""
from dataclasses import dataclass
import hashlib
from pathlib import Path
import stat

from decide import require


TARGETS = ("darwin-arm64", "linux-amd64", "linux-arm64")


@dataclass(frozen=True)
class Asset:
    path: Path
    size: int
    digest: str


def artifact_names(plan):
    stem = f"tau-app-{plan['version']}"
    return {plan["apk_name"], f"{stem}-arm64.dmg",
            *(f"{stem}-{target}.tar.gz" for target in TARGETS),
            *(f"update-{target}.json" for target in TARGETS)}


def _inspect_files(directory, names, *, producer):
    paths = {path.name: path for path in directory.iterdir()}
    if producer:
        require(paths.keys() == names, f"incorrect verified artifact inventory in {directory}")
    else:
        missing, extra = sorted(names - paths.keys()), sorted(paths.keys() - names)
        require(not (missing or extra), f"artifact inventory differs in {directory}: missing={missing}, extra={extra}")

    for name in sorted(paths):
        path = paths[name]
        info = path.lstat()
        regular = stat.S_ISREG(info.st_mode)
        if producer:
            require(regular and info.st_size, f"{name} must be a nonempty regular file")
        else:
            require(regular, f"{name} must be a regular file, not a directory or symlink")
        sha, size = hashlib.sha256(), 0
        with path.open("rb") as file:
            for block in iter(lambda: file.read(1024 * 1024), b""):
                sha.update(block)
                size += len(block)
        yield name, Asset(path, size, sha.hexdigest())


def hash_files(directory, names):
    return {name: asset.digest for name, asset in _inspect_files(directory, names, producer=True)}


def verify_files(directory, digests):
    assets = {}
    for name, asset in _inspect_files(directory, digests.keys(), producer=False):
        require(asset.size and asset.digest == digests[name],
                f"{name} is empty or differs from the verified job's SHA-256")
        assets[name] = asset
    return assets
