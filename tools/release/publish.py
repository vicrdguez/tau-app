"""Publish a verified Tau release from a flat artifact directory.

Run on ubuntu-24.04 from the full, exact push checkout. Set RELEASE_IDENTITY to
needs.decide.outputs.identity and GH_TOKEN to the protected publisher job's
GITHUB_TOKEN (contents: write, with draft visibility). Use the same push inputs
as decide.py. Keep the workflow release lock through this step.

Each prerequisite job must hash the final files it verified, before uploading
them as workflow artifacts, and export a JSON {basename: lowercase SHA-256 hex}
map as a job output. Pass the union of those maps as RELEASE_ARTIFACT_SHA256 via
job outputs, not via the artifact download. DIR contains just those files (no
sidecars); this command generates SHA256SUMS separately. Reuse the original
verified job outputs and bytes on retries. No signing credentials are needed.
"""
import argparse
from dataclasses import dataclass
import hashlib
import os
from pathlib import Path
import re
import stat
import sys
from tempfile import TemporaryDirectory
from urllib.parse import urlencode

from decide import MARKER, REPO, Rejected, Version, api, decision, decode, encode, git, positive, require


RELEASES = f"repos/{REPO}/releases"
TARGETS = ("darwin-arm64", "linux-amd64", "linux-arm64")
SUMS = "SHA256SUMS"
NOTES = """Desktop: Download the disk image for Apple silicon or the archive for your Linux architecture.

Android: Open the APK download in your browser. Android asks you to approve installation and may ask you to allow installs from that browser.
If you installed a debug-signed Tau APK, you must uninstall it before installing this signed release. Uninstalling clears local data, including pairing and drafts. Subsequent signed updates install over this release without uninstalling.

SHA256SUMS lists the SHA-256 checksum of each app download."""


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


def expected_digests(names):
    label = "RELEASE_ARTIFACT_SHA256"
    digests = decode(os.environ.get(label, ""), label)
    require(isinstance(digests, dict) and digests.keys() == names,
            f"{label} must contain exactly the verified artifact basenames for this identity")
    require(all(isinstance(d, str) and re.fullmatch(r"[0-9a-f]{64}", d) for d in digests.values()),
            f"{label} must contain lowercase SHA-256 hex digests")
    return digests


def verify_files(directory, digests):
    paths = {p.name: p for p in directory.iterdir()}
    missing, extra = sorted(digests.keys() - paths.keys()), sorted(paths.keys() - digests.keys())
    require(not (missing or extra), f"artifact inventory differs in {directory}: missing={missing}, extra={extra}")
    assets = {}
    for name in sorted(paths):
        path = paths[name]
        require(stat.S_ISREG(path.lstat().st_mode), f"{name} must be a regular file, not a directory or symlink")
        sha, size = hashlib.sha256(), 0
        with path.open("rb") as file:
            for block in iter(lambda: file.read(1024 * 1024), b""):
                sha.update(block)
                size += len(block)
        digest = sha.hexdigest()
        require(size and digest == digests[name], f"{name} is empty or differs from the verified job's SHA-256")
        assets[name] = Asset(path, size, digest)
    return assets


def write_checksums(path, assets):
    data = "".join(f"{assets[name].digest}  {name}\n" for name in sorted(assets)).encode("ascii")
    path.write_bytes(data)
    return Asset(path, len(data), hashlib.sha256(data).hexdigest())


def write_release(path, method, **fields):
    return api(path, "--method", method, "--input", "-", input=encode(fields))


def verify_release(entry, plan, release_id, *, draft):
    tag = plan["tag"]
    require(isinstance(entry, dict) and positive(entry.get("id")) and entry["id"] == release_id
            and entry.get("tag_name") == tag and entry.get("draft") is draft,
            f"release {release_id} is not the expected {'draft' if draft else 'public release'} for {tag}")
    require(entry.get("target_commitish") == plan["sha"],
            f"release {release_id} has conflicting target_commitish; expected exact SHA {plan['sha']}")
    require(entry.get("prerelease") is (plan["channel"] == "beta"),
            f"release {release_id} has a conflicting prerelease flag")
    body = entry.get("body")
    require(isinstance(body, str) and NOTES in body and plan["release_marker"] in body.splitlines()
            and len(MARKER.findall(body)) == 1, f"release {release_id} has conflicting release marker or notes")


def verify_asset(entry, name, asset):
    require(isinstance(entry, dict) and entry.get("name") == name and entry.get("state") == "uploaded"
            and type(entry.get("size")) is int and entry["size"] == asset.size
            and entry.get("digest") == f"sha256:{asset.digest}",
            f"remote asset {name} has conflicting state, size or SHA-256 digest; inspect the release asset")


def inventory(path, assets, *, complete):
    pages = api(f"{path}/assets?per_page=100", "--paginate", "--slurp")
    require(isinstance(pages, list) and pages and all(isinstance(page, list) for page in pages),
            f"invalid GitHub asset pages for {path}")
    present = set()
    for page in pages:
        for entry in page:
            name = entry.get("name") if isinstance(entry, dict) else None
            require(isinstance(name, str) and name in assets, f"unexpected remote asset {name!r} in {path}")
            require(name not in present, f"duplicate remote asset {name} in {path}")
            verify_asset(entry, name, assets[name])
            present.add(name)
    missing = assets.keys() - present
    require(not complete or not missing, f"incomplete remote inventory in {path}: missing {', '.join(sorted(missing))}")
    return present


def verify_latest(plan, *, allow_newer):
    if plan["channel"] == "beta":
        return  # GitHub excludes prereleases from Latest; the PATCH also explicitly opts out.
    latest = api(f"{RELEASES}/latest")
    require(isinstance(latest, dict) and latest.get("draft") is False and latest.get("prerelease") is False
            and positive(latest.get("id")), "GitHub's latest release is not a public stable release")
    if (latest["id"], latest.get("tag_name")) != (plan["release_id"], plan["tag"]):
        require(allow_newer and Version.parse(latest.get("tag_name")).order > Version.parse(plan["tag"]).order,
                f"GitHub's latest release is not the expected stable release {plan['tag']}; inspect Latest")


def publish(directory, scratch):
    expected = os.environ.get("RELEASE_IDENTITY")
    require(expected, "set RELEASE_IDENTITY to the exact output of the planning job")
    require(git("cannot check checkout depth", "rev-parse", "--is-shallow-repository") == "false",
            "publisher requires a full checkout (fetch-depth: 0)")
    plan = decision(expected)
    digests = expected_digests(artifact_names(plan))
    files = verify_files(directory, digests)
    assets = {**files, SUMS: write_checksums(scratch / SUMS, files)}
    tag, status = plan["tag"], plan["status"]
    beta = plan["channel"] == "beta"
    release_id = plan["release_id"]
    if status == "new":
        entry = write_release(RELEASES, "POST", tag_name=tag, target_commitish=plan["sha"], name=tag,
                              body=f"{NOTES}\n\n{plan['release_marker']}", draft=True, prerelease=beta,
                              make_latest="false")
        release_id = entry.get("id") if isinstance(entry, dict) else None
        require(positive(release_id), f"GitHub did not confirm the new draft ID for {tag}")
    else:
        entry = api(f"{RELEASES}/{release_id}")
    path = f"{RELEASES}/{release_id}"
    verify_release(entry, plan, release_id, draft=status != "published")
    present = inventory(path, assets, complete=status == "published")
    if status == "published":
        verify_latest(plan, allow_newer=True)
        print(f"Verified existing release {tag}; no changes")
        return

    for name, asset in assets.items():
        if name not in present:
            endpoint = f"https://uploads.github.com/{path}/assets?{urlencode({'name': name})}"
            uploaded = api(endpoint, "--method", "POST", "--header", "Content-Type: application/octet-stream",
                           "--input", str(asset.path))
            verify_asset(uploaded, name, asset)

    # Hash the input again before the last source/history check. Only the same
    # draft seen in the authenticated listing may be opened to the public.
    require(verify_files(directory, digests) == files, "verified artifact files changed during upload")
    final = decision(expected)
    require(final["release_id"] == release_id and final["status"] == "draft",
            f"draft {tag} ({release_id}) is no longer visible as the same draft; inspect GitHub and retry")
    verify_release(api(path), final, release_id, draft=True)
    inventory(path, assets, complete=True)
    public = write_release(path, "PATCH", draft=False, make_latest="false" if beta else "true")
    verify_release(public, final, release_id, draft=False)
    confirmed = decision(expected)  # Includes checking the live tag; never create or move it ourselves.
    require(confirmed["release_id"] == release_id and confirmed["status"] == "published",
            f"GitHub did not confirm public release {tag} ({release_id}); inspect GitHub and retry")
    verify_latest(confirmed, allow_newer=False)
    print(f"Published {tag} (release {release_id})")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("directory", type=Path, help="flat directory of verified artifacts")
    args = parser.parse_args()
    try:
        with TemporaryDirectory(prefix="tau-release-") as scratch:
            publish(args.directory, Path(scratch))
    except (Rejected, OSError, KeyError, ValueError) as error:
        print(f"release publisher: {error}\n"
              "Inspect GitHub Releases and retry with the same identity and original verified files. "
              "If a draft contains a visibly failed upload, have a release maintainer inspect and remove only that failed asset before retrying. "
              "Do not relabel a draft, move a tag, or modify a public release to force a retry.",
              file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
