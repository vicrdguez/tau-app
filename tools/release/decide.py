"""Read-only Tau release decision, used at planning and again before publication.

Run from a full checkout of the push SHA with origin pointing at the repository.
The authenticated list must include drafts for the publication check; contents:read
makes planning provisional. Pass --expect the exact prior `identity` job output
before publishing. Only `new` and `draft` may proceed; `published` is a no-op.
Store `release_marker` as its own unchanged line in the release body, including
when creating a draft. Set a beta draft's target_commitish to `sha`; for stable,
the existing tag is authoritative. A human must promote the workflow tree to main
before enabling releases. Artifact verification and all writes belong to the publisher.
"""
import argparse
from dataclasses import asdict, dataclass
from datetime import datetime
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from typing import Optional


REPO = "vicrdguez/tau-app"
CODE_BASE = 100
MAX_CODE = 2_100_000_000
CORE = r"(0|[1-9][0-9]*)"
TAG = re.compile(rf"v{CORE}\.{CORE}\.{CORE}(?:-beta\.([1-9][0-9]*))?")
MARKER = re.compile(r"^<!-- tau-release: (.+) -->$", re.MULTILINE)
BOOTSTRAP = (0, 1, 0)
MAIN = "refs/remotes/origin/main"
TRUNK = "refs/remotes/origin/trunk"


class Rejected(Exception):
    pass


def require(ok, reason):
    if not ok:
        raise Rejected(reason)


def encode(value):
    return json.dumps(value, separators=(",", ":"))


def is_sha(value):
    return isinstance(value, str) and re.fullmatch(r"[0-9a-f]{40}", value) and value != "0" * 40


def positive(value):
    return type(value) is int and value > 0


def env_number(name):
    value = os.environ.get(f"GITHUB_{name.upper()}", "")
    require(re.fullmatch(r"[1-9][0-9]*", value), f"invalid GitHub {name}: expected positive integer")
    return int(value)


def command(args, why, *, input=None):
    result = subprocess.run(args, text=True, capture_output=True, input=input)
    require(result.returncode == 0, f"{why}: {' '.join(result.stderr.splitlines())}")
    return result.stdout.strip()


def git(why, *args):
    return command(["git", *args], why)


def decode(text, label):
    try:
        return json.loads(text)
    except json.JSONDecodeError as error:
        raise Rejected(f"invalid JSON from {label}: {error}") from error


def api(path, *flags, input=None):
    require(os.environ.get("GH_TOKEN"), "set GH_TOKEN to the job's GitHub token before accessing releases")
    return decode(command(["gh", "api", "--hostname", "github.com", path, *flags],
                          f"GitHub request failed for {path}", input=input), path)


@dataclass(frozen=True)
class Version:
    core: tuple
    beta: Optional[int] = None

    @staticmethod
    def parse(tag):
        match = TAG.fullmatch(tag) if isinstance(tag, str) else None
        require(match, f"expected a canonical vX.Y.Z or vX.Y.Z-beta.N tag, got {tag!r}")
        major, minor, patch, beta = match.groups()
        return Version((int(major), int(minor), int(patch)), int(beta) if beta else None)

    @property
    def order(self):
        return (*self.core, self.beta is None, self.beta or 0)

    @property
    def tag(self):
        core = ".".join(map(str, self.core))
        return f"v{core}" if self.beta is None else f"v{core}-beta.{self.beta}"


@dataclass(frozen=True)
class Run:
    sha: str
    run_id: int
    run_number: int

    @property
    def version_code(self):
        return CODE_BASE + self.run_number


@dataclass(frozen=True)
class Identity:
    run: Run
    version: Version

    def outputs(self):
        version = self.version.tag[1:]
        return dict(**asdict(self.run), channel="stable" if self.version.beta is None else "beta",
                    version=version, tag=self.version.tag, version_code=self.run.version_code,
                    apk_name=f"tau-phone-{version}-{self.run.version_code}.apk")


@dataclass(frozen=True)
class Push:
    run: Run
    stable: Optional[Version]
    attempt: int


def source():
    env = os.environ
    require(env.get("TAU_RELEASES") == "true", "TAU_RELEASES must be 'true'")
    require(env.get("GITHUB_EVENT_NAME") == "push", "only GitHub push events are eligible")
    require(env.get("GITHUB_REPOSITORY") == REPO, f"release repository must be {REPO}")
    require(env.get("GITHUB_REF_PROTECTED") == "true", "release push ref is not protected")
    event = decode(Path(env["GITHUB_EVENT_PATH"]).read_text(), "GitHub push event")
    require(isinstance(event, dict), "malformed GitHub push event")
    repo = event.get("repository")
    require(isinstance(repo, dict) and repo.get("full_name") == REPO, "unexpected push repository")
    require(event.get("forced") is False and event.get("deleted") is False,
            "forced or deleted push (or missing push flags) cannot release")
    ref = env.get("GITHUB_REF", "")
    require(event.get("ref") == ref, "push ref does not match the workflow ref")
    raw_sha, after = env.get("GITHUB_SHA"), event.get("after")
    require(is_sha(raw_sha) and is_sha(after), "invalid workflow or push SHA")
    number, run_id, attempt = (env_number(field) for field in ("run_number", "run_id", "run_attempt"))
    require(CODE_BASE + number <= MAX_CODE, f"run {number} exceeds Android's versionCode limit")

    main_refspec = f"+refs/heads/main:{MAIN}"
    stable = None
    if ref == "refs/heads/trunk":
        require(raw_sha == after, "trunk push event SHA does not match GitHub SHA")
        git("cannot fetch live main and trunk", "fetch", "--no-tags", "origin",
            main_refspec, f"+refs/heads/trunk:{TRUNK}")
        sha, ancestry = raw_sha, TRUNK
    else:
        require(ref.startswith("refs/tags/"), "release ref must be trunk or a stable tag")
        stable = Version.parse(ref[len("refs/tags/"):])
        require(stable.beta is None, "stable pushes require a canonical vX.Y.Z tag, not a beta tag")
        sender = event.get("sender")
        login = sender.get("login") if isinstance(sender, dict) else None
        require(isinstance(login, str) and login and not login.endswith("[bot]") and sender.get("type") == "User",
                "a stable tag must be pushed by a human GitHub user (not a bot or app)")
        git("cannot fetch live tag and main; check that the tag still exists", "fetch", "--no-tags",
            "origin", main_refspec, f"+{ref}:{ref}")
        sha = git("live tag must peel to a commit", "rev-parse", "--verify", f"{ref}^{{commit}}")
        tag_object = git("cannot resolve live tag", "rev-parse", "--verify", ref)
        require(raw_sha in (sha, tag_object), f"live tag {stable.tag} does not match the workflow SHA")
        require(after in (sha, tag_object), f"live tag {stable.tag} does not match the push event SHA")
        ancestry = MAIN

    head = git("cannot resolve checkout", "rev-parse", "--verify", "HEAD^{commit}")
    require(head == sha, f"checkout is {head}; use the exact push commit {sha}")
    branch = ancestry.rsplit("/", 1)[1]
    git(f"push commit {sha} must be an ancestor of {branch}; check protection and promotion",
        "merge-base", "--is-ancestor", sha, ancestry)
    git("push and live main have different .github/workflows; a human promotion of the workflow tree is required",
        "diff", "--quiet", MAIN, sha, "--", ".github/workflows")
    return Push(Run(sha, run_id, number), stable, attempt)


def marker_run(body):
    lines = MARKER.findall(body) if isinstance(body, str) else []
    if len(lines) != 1:
        return None
    try:
        data = json.loads(lines[0])
    except json.JSONDecodeError:
        return None
    if (not isinstance(data, dict) or data.keys() != {"sha", "run_id", "run_number"}
            or not is_sha(data["sha"]) or not positive(data["run_id"])
            or not positive(data["run_number"]) or CODE_BASE + data["run_number"] > MAX_CODE):
        return None
    return Run(**data)


def timestamp(value, label):
    require(isinstance(value, str) and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", value),
            f"missing or invalid {label} timestamp")
    try:
        return datetime.fromisoformat(value[:-1] + "+00:00")
    except ValueError as error:
        raise Rejected(f"invalid {label} timestamp: {value}") from error


@dataclass(frozen=True)
class Release:
    id: int
    identity: Identity
    published: Optional[datetime]


def read_release(entry, run):
    tag = entry.get("tag_name")
    version = Version.parse(tag)
    require(run is not None, f"{tag} has a missing or invalid Tau release marker; inspect the release body")
    require(entry.get("prerelease") is (version.beta is not None), f"{tag} has a conflicting prerelease flag")
    require(version.beta is None or version.beta == run.run_number, f"{tag} conflicts with its marker run number")
    identity = Identity(run, version)
    published = None
    if entry["draft"]:
        require(version.beta is None or entry.get("target_commitish") == run.sha,
                f"draft {tag} has conflicting target_commitish; require the exact source SHA {run.sha}")
    else:
        published = timestamp(entry.get("published_at"), f"{tag} published_at")
        apk = identity.outputs()["apk_name"]
        assets = entry.get("assets")
        require(isinstance(assets, list) and sum(isinstance(a, dict) and a.get("name") == apk for a in assets) == 1,
                f"public release {tag} does not have exactly one expected APK ({apk}); inspect the release")
    return Release(entry["id"], identity, published)


def resolve(push, pages, expected):
    require(isinstance(pages, list) and pages and all(isinstance(page, list) for page in pages),
            "invalid GitHub release pages; expected a paginated list")
    public, drafts, ids = [], [], set()
    for page in pages:
        for entry in page:
            require(isinstance(entry, dict), "invalid GitHub release entry")
            require(type(entry.get("draft")) is bool, "GitHub release is missing its boolean draft flag")
            release_id = entry.get("id")
            require(positive(release_id), "invalid GitHub release id")
            require(release_id not in ids, f"multiple releases with id {release_id}; re-read GitHub state")
            ids.add(release_id)
            run = marker_run(entry.get("body"))
            if entry["draft"]:
                drafts.append((entry, run))
            else:
                public.append(read_release(entry, run))

    public.sort(key=lambda release: release.identity.run.run_number)
    last_stable = last_beta = None
    last_order = Version(BOOTSTRAP, 0).order
    last_number, last_time = 0, None
    public_ids = set()
    for release in public:
        identity = release.identity
        require(identity.run.run_number > last_number and identity.version.order > last_order
                and identity.run.run_id not in public_ids and (last_time is None or release.published >= last_time),
                f"public release {identity.version.tag} violates Tau publication order; inspect published history")
        last_number, last_order, last_time = identity.run.run_number, identity.version.order, release.published
        public_ids.add(identity.run.run_id)
        if identity.version.beta is None:
            last_stable = release
        else:
            last_beta = release

    run = push.run
    version = push.stable
    if version is None:
        major, minor, patch = last_stable.identity.version.core if last_stable else BOOTSTRAP
        version = Version((major, minor, patch + (1 if last_stable else 0)), run.run_number)

    def claims_run(owner):
        return owner is not None and (owner.run_id == run.run_id or owner.run_number == run.run_number)

    matches = [release for release in public
               if release.identity.version == version or claims_run(release.identity.run)]
    matches.extend(read_release(entry, owner) for entry, owner in drafts
                   if entry.get("tag_name") == version.tag or claims_run(owner))
    require(len(matches) <= 1, f"multiple releases claim {version.tag} or run {run.run_number}; inspect GitHub releases")
    release = matches[0] if matches else None
    identity = release.identity if release else Identity(run, version)
    require(identity.run == run and (push.stable == identity.version or
                                     (push.stable is None and identity.version.beta is not None)),
            f"{identity.version.tag} conflicts with push/run {run.run_number}; inspect the tag and release marker")
    # A completed retry is a no-op even if newer releases now exist.
    if not release or not release.published:
        require(run.run_number > last_number,
                f"stale Android versionCode {run.version_code}; already published through {CODE_BASE + last_number}")
        require(identity.version.order > last_order,
                f"{identity.version.tag} is not strictly newer in SemVer than published releases or bootstrap betas")
        require(identity.version == version,
                f"draft {identity.version.tag} no longer matches {version.tag}; start with a new eligible push")
        if push.stable is None and last_beta:
            previous = last_beta.identity.run.sha
            require(run.sha != previous, "beta source must advance past the last published beta commit")
            git("beta source must advance from the last published beta commit", "merge-base", "--is-ancestor",
                previous, run.sha)
        if push.stable is None and push.attempt > 1 and not release and last_stable and expected is None:
            # Without a draft or earlier job output we cannot tell which side of a
            # stable publication the first decision ran on. Never guess a new core.
            info = api(f"repos/{REPO}/actions/runs/{run.run_id}")
            require(isinstance(info, dict), "malformed GitHub workflow run")
            created = timestamp(info.get("created_at"), "workflow run created_at")
            require(last_stable.published < created,
                    "a newer stable may have changed this beta retry's version; start with a new trunk push")
    return identity, release


def check_beta_tag(identity, release):
    tag = "refs/tags/" + identity.version.tag
    listing = git(f"cannot read live tag {tag}", "ls-remote", "--tags", "origin", tag, tag + "^{}")
    refs = dict(reversed(line.split("\t", 1)) for line in listing.splitlines())
    target = refs.get(tag + "^{}", refs.get(tag))
    if target is not None:
        require(release is not None and target == identity.run.sha,
                f"live tag {tag} conflicts with run {identity.run.run_number}; inspect it before retrying")
    elif release and release.published:
        raise Rejected(f"public release {identity.version.tag} is missing its live tag; inspect the release")


def decision(expected):
    """Resolve the same decision used by --expect without exporting job outputs."""
    push = source()
    pages = api(f"repos/{REPO}/releases?per_page=100", "--paginate", "--slurp")
    identity, release = resolve(push, pages, expected)
    outputs = identity.outputs()
    encoded = encode(outputs)
    require(expected is None or expected == encoded,
            f"release identity changed (now {outputs['tag']}); do not publish these artifacts")
    if push.stable is None:
        check_beta_tag(identity, release)
    status = "new" if not release else "published" if release.published else "draft"
    return dict(outputs, identity=encoded, status=status, release_id=release.id if release else "",
                release_marker=f"<!-- tau-release: {encode(asdict(identity.run))} -->")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--expect", help="exact `identity` output from planning, required by the publisher")
    args = parser.parse_args()
    try:
        outputs = decision(args.expect)
        if path := os.environ.get("GITHUB_OUTPUT"):
            with open(path, "a") as file:
                file.writelines(f"{key}={value}\n" for key, value in outputs.items())
        print(encode(outputs))
    except (Rejected, OSError, KeyError, ValueError) as error:
        print(f"release decision: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
