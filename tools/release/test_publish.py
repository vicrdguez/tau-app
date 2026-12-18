"""Run the real publisher CLI against local Git and an offline, stateful gh fixture."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from urllib.parse import parse_qs, urlsplit


PUBLISH = Path(__file__).with_name("publish.py").resolve()
REPO = "vicrdguez/tau-app"
STAMP = "2026-01-02T00:00:00Z"


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def git(path, *args):
    return subprocess.check_output(["git", *args], cwd=path, text=True).strip()


def gh_fixture():
    """Each gh invocation sees committed fixture state, including across CLI retries."""
    assert os.environ["GH_TOKEN"] == "offline-publisher"
    assert sys.argv[1:4] == ["api", "--hostname", "github.com"], sys.argv
    url, *options = sys.argv[4:]
    parsed = urlsplit(url)
    parts = parsed.path.lstrip("/").split("/")
    assert parts[:3] == ["repos", *REPO.split("/")], url
    route = parts[3:]
    query = parse_qs(parsed.query)
    method = options[options.index("--method") + 1] if "--method" in options else "GET"
    state_path = Path(os.environ["FIXTURE_STATE"])
    state = json.loads(state_path.read_text())
    fault = os.environ.get("FIXTURE_FAULT", "")
    releases = state["releases"]
    state["requests"].append([method, route])

    def finish(value=None, *, error=None):
        state_path.write_text(json.dumps(state))
        if error:
            sys.exit(error)
        print(json.dumps(value))
        sys.exit(0)

    def pages(items):
        assert query == {"per_page": ["100"]}, url
        assert options == ["--paginate", "--slurp"], options
        # Split over pages even when this small dataset would fit on one page.
        return [[]] + [[item] for item in items]

    if method != "GET" and fault == "read-only":
        finish(error="HTTP 403: Resource not accessible by integration")
    if route == ["releases"]:
        if method == "GET":
            if fault == "list unavailable":
                finish(error="HTTP 503: listing unavailable")
            if fault == "late stable" and any(r["assets"] for r in releases):
                version = "0.1.0"
                sha = os.environ["FIXTURE_MAIN"]
                releases.insert(0, dict(id=901, tag_name=f"v{version}", target_commitish=sha,
                                        draft=False, prerelease=False, published_at=STAMP,
                                        body=f'<!-- tau-release: {json.dumps(dict(sha=sha, run_id=1006, run_number=6))} -->',
                                        assets=[dict(name="tau-phone-0.1.0-106.apk")]))
            finish(pages([r for r in releases if not r["draft"] or fault != "hide drafts"]))
        assert method == "POST" and not parsed.netloc, (method, url)
        assert options == ["--method", "POST", "--input", "-"], options
        body = json.load(sys.stdin)
        assert body["draft"] is True, "attempted public creation"
        assert not any(r["tag_name"] == body["tag_name"] for r in releases), "duplicate release creation"
        assert body.get("make_latest", "false") == "false", "draft should not change Latest"
        draft = dict(body, id=100 + len(releases), assets=[], published_at=None)
        releases.append(draft)
        state["writes"].append(["create", body])
        finish(draft, error="HTTP 503: response lost after creating draft" if fault == "lost create" else None)
    if route == ["releases", "latest"]:
        latest = next((r for r in releases if r["id"] == state["latest"]), None)
        finish(latest, error=None if latest else "HTTP 404: no latest release")

    release = next(r for r in releases if str(r["id"]) == route[1])
    if route[2:] == ["assets"]:
        if method == "GET":
            finish(pages(release["assets"]))
        assert method == "POST" and parsed.scheme == "https" and parsed.netloc == "uploads.github.com", url
        assert release["draft"], "attempted upload on public release"
        assert options[:5] == ["--method", "POST", "--header", "Content-Type: application/octet-stream", "--input"]
        name, = query["name"]
        assert not any(a["name"] == name for a in release["assets"]), "attempted replacement"
        if fault == "failed upload" and len(release["assets"]) == 2:
            finish(error="HTTP 503: upload rejected")
        data = Path(options[5]).read_bytes()
        asset = dict(id=300 + len(release["assets"]), name=name, size=len(data), state="uploaded",
                     digest="sha256:" + sha256(data if fault != "corrupt upload" else b"wrong bytes"))
        release["assets"].append(asset)
        state["writes"].append(["upload", name])
        if name == "SHA256SUMS":
            state["checksums"] = data.decode()
        if len(release["assets"]) == 9:
            if fault == "changed files":
                next(Path(os.environ["FIXTURE_DIR"]).glob("*.apk")).write_bytes(b"changed after upload")
            if fault == "changed event":
                event = Path(os.environ["GITHUB_EVENT_PATH"])
                event.write_text(json.dumps(dict(json.loads(event.read_text()), forced=True)))
            if fault == "corrupt inventory":
                for entry in release["assets"]:
                    if entry["name"] == "SHA256SUMS":
                        # The upload response is fine; the remote inventory is not.
                        release["assets"][release["assets"].index(entry)] = dict(entry, digest="sha256:" + "0" * 64)
        finish(asset, error="HTTP 503: response lost after storing asset" if fault == "lost upload" else None)

    assert len(route) == 2, route
    if method == "GET":
        finish(release)
    assert method == "PATCH" and release["draft"], "attempted to change a public release"
    assert len(release["assets"]) == 9, "attempted premature exposure"
    assert options == ["--method", "PATCH", "--input", "-"], options
    patch = json.load(sys.stdin)
    assert patch == {"draft": False, "make_latest": "false" if release["prerelease"] else "true"}, patch
    state["writes"].append(["publish", patch])
    release.update(draft=False, published_at=STAMP)
    remote = os.environ["FIXTURE_REMOTE"]
    if release["prerelease"]:
        git(remote, "tag", release["tag_name"], release["target_commitish"])
    elif fault != "ignored latest":
        state["latest"] = release["id"]
    finish(release, error="HTTP 503: response lost after publishing" if fault == "lost publish" else None)


class PublishCLI(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.root = Path(tmp.name)
        cls.template = cls.root / "template"
        cls.template.mkdir()
        git(cls.template, "init", "-qb", "main")
        git(cls.template, "config", "user.name", "Release test")
        git(cls.template, "config", "user.email", "test@example.invalid")
        git(cls.template, "commit", "-qm", "promotion", "--allow-empty")
        cls.main = git(cls.template, "rev-parse", "HEAD")
        git(cls.template, "tag", "-a", "v0.1.0", "-m", "stable tag")
        git(cls.template, "switch", "-qc", "trunk")
        git(cls.template, "commit", "-qm", "eligible beta", "--allow-empty")
        cls.beta = git(cls.template, "rev-parse", "HEAD")
        workflow = cls.template / ".github/workflows/release.yml"
        workflow.parent.mkdir(parents=True)
        workflow.write_text("new workflow\n")
        git(cls.template, "add", ".github")
        git(cls.template, "commit", "-qm", "unpromoted workflow")
        cls.unpromoted = git(cls.template, "rev-parse", "HEAD")
        bin_dir = cls.root / "bin"
        bin_dir.mkdir()
        cls.gh = bin_dir / "gh"
        cls.gh.write_text(f"#!{sys.executable}\n" + Path(__file__).read_text())
        cls.gh.chmod(0o755)

    def setUp(self):
        tmp = tempfile.TemporaryDirectory(dir=self.root)
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.remote = self.work / "remote.git"
        self.checkout = self.work / "checkout"
        git(self.work, "clone", "-q", "--bare", str(self.template), str(self.remote))
        git(self.work, "clone", "-q", "--no-local", str(self.remote), str(self.checkout))
        self.state_path = self.work / "github.json"
        self.store(dict(releases=[], requests=[], writes=[], latest=None))
        self.artifacts = self.work / "verified"
        self.artifacts.mkdir()
        self.prepare()

    def state(self):
        return json.loads(self.state_path.read_text())

    def store(self, state):
        self.state_path.write_text(json.dumps(state))

    def prepare(self, *, stable=False, sha=None):
        self.sha = sha or (self.main if stable else self.beta)
        self.version = "0.1.0" if stable else "0.1.0-beta.7"
        self.tag = f"v{self.version}"
        self.apk = f"tau-phone-{self.version}-107.apk"
        self.ref = f"refs/tags/{self.tag}" if stable else "refs/heads/trunk"
        self.identity = json.dumps(dict(sha=self.sha, run_id=1007, run_number=7,
                                        channel="stable" if stable else "beta", version=self.version,
                                        tag=self.tag, version_code=107, apk_name=self.apk), separators=(",", ":"))
        git(self.checkout, "checkout", "-q", "--detach", self.sha)
        for path in self.artifacts.iterdir():
            path.unlink()
        self.payloads = {self.apk: b"signed apk", f"tau-app-{self.version}-arm64.dmg": b"signed dmg"}
        for target in ("darwin-arm64", "linux-amd64", "linux-arm64"):
            self.payloads[f"tau-app-{self.version}-{target}.tar.gz"] = f"signed for {target}".encode()
            self.payloads[f"update-{target}.json"] = f"verified metadata for {target}".encode()
        for name, data in self.payloads.items():
            (self.artifacts / name).write_bytes(data)
        self.digests = {name: sha256(data) for name, data in self.payloads.items()}

    def invoke(self, fault="", **overrides):
        event = self.work / "push.json"
        event.write_text(json.dumps(dict(ref=self.ref, after=self.sha, repository=dict(full_name=REPO),
                                         forced=False, deleted=False, sender=dict(login="owner", type="User"))))
        env = dict(os.environ, PATH=f"{self.gh.parent}:{os.environ['PATH']}", GH_TOKEN="offline-publisher",
                   TAU_RELEASES="true", GITHUB_EVENT_NAME="push", GITHUB_REPOSITORY=REPO,
                   GITHUB_EVENT_PATH=str(event), GITHUB_REF=self.ref, GITHUB_SHA=self.sha,
                   GITHUB_REF_PROTECTED="true", GITHUB_RUN_NUMBER="7", GITHUB_RUN_ID="1007",
                   GITHUB_RUN_ATTEMPT="2" if self.state()["writes"] else "1",
                   RELEASE_IDENTITY=self.identity, RELEASE_ARTIFACT_SHA256=json.dumps(self.digests),
                   FIXTURE_STATE=str(self.state_path), FIXTURE_REMOTE=str(self.remote),
                   FIXTURE_MAIN=self.main, FIXTURE_DIR=str(self.artifacts), FIXTURE_FAULT=fault,
                   GITHUB_OUTPUT=str(self.work / "job-output"))
        env.update(overrides)
        result = subprocess.run([sys.executable, "-B", str(PUBLISH), str(self.artifacts)], cwd=self.checkout,
                                env=env, capture_output=True, text=True, timeout=15)
        self.assertFalse((self.work / "job-output").exists(), "publisher overwrote planning outputs")
        return result

    def rejected(self, diagnostic, **kwargs):
        result = self.invoke(**kwargs)
        self.assertNotEqual(result.returncode, 0, result)
        self.assertIn(diagnostic, result.stderr)
        self.assertNotIn("Traceback", result.stderr)

    def success(self, **kwargs):
        result = self.invoke(**kwargs)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(self.tag, result.stdout)

    def assert_draft_only(self):
        self.assertFalse(any(r[0] == "PATCH" for r in self.state()["requests"]))
        self.assertTrue(all(r["draft"] for r in self.state()["releases"] if r["id"] != 901))
        self.assertEqual(git(self.remote, "tag", "--list", "v*-beta.*"), "")

    def assert_complete(self, *, stable=False):
        state = self.state()
        (release,) = state["releases"]
        self.assertEqual((release["tag_name"], release["target_commitish"], release["draft"], release["prerelease"]),
                         (self.tag, self.sha, False, not stable))
        self.assertEqual(git(self.remote, "rev-parse", f"refs/tags/{self.tag}^{{commit}}"), self.sha)
        marker = "<!-- tau-release: " + json.dumps(dict(sha=self.sha, run_id=1007, run_number=7), separators=(",", ":")) + " -->"
        self.assertIn(marker, release["body"].splitlines())
        for word in ("debug", "uninstall", "local data"):
            self.assertIn(word, release["body"].lower())
        checksums = "".join(f"{digest}  {name}\n" for name, digest in sorted(self.digests.items()))
        self.assertEqual(state["checksums"], checksums)
        self.assertEqual({a["name"]: a["digest"] for a in release["assets"]},
                         {name: f"sha256:{digest}" for name, digest in
                          dict(self.digests, SHA256SUMS=sha256(checksums.encode())).items()})
        self.assertCountEqual([x[1] for x in state["writes"] if x[0] == "upload"], [*self.payloads, "SHA256SUMS"])
        self.assertEqual([x[0] for x in state["writes"]].count("create"), 1)
        self.assertEqual([x[0] for x in state["writes"]].count("publish"), 1)
        self.assertEqual(state["latest"], release["id"] if stable else None)
        self.assertNotIn("SHA256SUMS", {p.name for p in self.artifacts.iterdir()})
        requests = state["requests"]
        upload = max(i for i, r in enumerate(requests) if r[0] == "POST" and r[1][-1] == "assets")
        publish = next(i for i, r in enumerate(requests) if r[0] == "PATCH")
        self.assertIn(["GET", ["releases"]], requests[upload + 1:publish])
        self.assertIn(["GET", ["releases", str(release["id"]), "assets"]], requests[upload + 1:publish])

    def test_beta_publish_and_verified_noop(self):
        self.success()
        self.assert_complete()
        before = self.state()["writes"]
        self.success()
        self.assertEqual(self.state()["writes"], before)

    def test_stable_publish_uses_existing_annotated_tag_and_sets_latest(self):
        self.prepare(stable=True)
        tag_object = git(self.remote, "rev-parse", f"refs/tags/{self.tag}")
        self.success(GITHUB_SHA=tag_object)
        self.assert_complete(stable=True)
        self.assertEqual(git(self.remote, "rev-parse", f"refs/tags/{self.tag}"), tag_object)
        state = self.state()
        state["releases"].append(dict(id=999, tag_name="v0.2.0", target_commitish=self.main,
                                      draft=False, prerelease=False, published_at=STAMP,
                                      body=f'<!-- tau-release: {json.dumps(dict(sha=self.main, run_id=1008, run_number=8))} -->',
                                      assets=[dict(name="tau-phone-0.2.0-108.apk")]))
        state["latest"] = 999
        self.store(state)
        self.success()
        self.assertEqual(self.state()["writes"], state["writes"])
        self.assertEqual(self.state()["latest"], 999)

    def test_stable_does_not_report_success_if_github_ignored_latest(self):
        self.prepare(stable=True)
        self.rejected("latest release", fault="ignored latest")
        writes = self.state()["writes"]
        self.rejected("latest release")
        self.assertEqual(self.state()["writes"], writes)

    def test_permissions_and_paginated_listing_fail_closed(self):
        self.rejected("GH_TOKEN", GH_TOKEN="")
        self.rejected("listing unavailable", fault="list unavailable")
        self.rejected("403", fault="read-only")
        self.assertEqual(self.state()["writes"], [])
        self.rejected("draft", fault="hide drafts")
        self.assert_draft_only()
        self.success()
        self.assert_complete()

    def test_wrong_planned_identity_or_ineligible_source_cannot_write(self):
        self.rejected("RELEASE_IDENTITY", RELEASE_IDENTITY="")
        self.rejected("identity changed", RELEASE_IDENTITY=self.identity.replace("-beta.7", "-beta.8"))
        self.rejected("protected", GITHUB_REF_PROTECTED="false")
        git(self.checkout, "checkout", "-q", "--detach", self.main)
        self.rejected("exact push commit")
        self.prepare(sha=self.unpromoted)
        self.rejected("human promotion")
        git(self.checkout, "fetch", "-q", "--depth=1", "origin", "trunk")
        self.rejected("full checkout")
        self.assertEqual(self.state()["writes"], [])

    def test_input_must_match_verified_job_output_and_exact_regular_file_inventory(self):
        path = self.artifacts / self.apk
        self.rejected("RELEASE_ARTIFACT_SHA256", RELEASE_ARTIFACT_SHA256="")
        self.rejected("RELEASE_ARTIFACT_SHA256", RELEASE_ARTIFACT_SHA256="{")
        self.rejected("RELEASE_ARTIFACT_SHA256", RELEASE_ARTIFACT_SHA256="{}")
        path.unlink()
        self.rejected(f"release publisher: artifact inventory differs in {self.artifacts}: "
                      f"missing={[self.apk]}, extra=[]\n")
        not_regular = f"release publisher: {self.apk} must be a regular file, not a directory or symlink\n"
        path.mkdir()
        self.rejected(not_regular)
        path.rmdir()
        identical = self.work / "identical.apk"
        identical.write_bytes(self.payloads[self.apk])
        path.symlink_to(identical)
        self.rejected(not_regular)
        path.unlink()
        empty_or_changed = f"release publisher: {self.apk} is empty or differs from the verified job's SHA-256\n"
        path.write_bytes(b"")
        self.rejected(empty_or_changed)
        path.write_bytes(b"same name, not the verified apk")
        self.rejected(empty_or_changed)
        path.write_bytes(self.payloads[self.apk])
        (self.artifacts / "SHA256SUMS").write_text("untrusted check file")
        self.rejected("SHA256SUMS")
        self.assertEqual(self.state()["writes"], [])

    def test_late_stable_on_paginated_recheck_leaves_draft(self):
        self.rejected("draft", fault="late stable")
        self.assert_draft_only()

    def test_changed_event_after_upload_leaves_draft(self):
        self.rejected("forced or deleted", fault="changed event")
        self.assert_draft_only()

    def test_changed_files_after_upload_leave_draft(self):
        self.rejected(self.apk, fault="changed files")
        self.assert_draft_only()

    def test_lost_create_response_recovers_matching_draft(self):
        self.rejected("response lost", fault="lost create")
        self.assert_draft_only()
        self.success()
        self.assert_complete()

    def test_rejected_upload_recovers_partial_draft(self):
        self.rejected("upload rejected", fault="failed upload")
        self.assert_draft_only()
        self.success()
        self.assert_complete()

    def test_stored_upload_with_lost_response_is_not_replaced(self):
        self.rejected("response lost", fault="lost upload")
        self.assert_draft_only()
        self.success()
        self.assert_complete()

    def test_lost_publish_response_does_not_publish_twice(self):
        self.rejected("response lost", fault="lost publish")
        self.assert_complete()
        writes = self.state()["writes"]
        self.success()
        self.assertEqual(self.state()["writes"], writes)

    def test_conflicting_draft_is_not_relabelled(self):
        self.rejected("response lost", fault="lost create")
        original = self.state()
        for changes, error in [(dict(tag_name="v9.9.9-beta.7"), "draft"),
                               (dict(target_commitish="main"), "target_commitish"),
                               (dict(body="no marker"), "release marker"),
                               (dict(prerelease=False), "prerelease")]:
            with self.subTest(changes=changes):
                self.store(dict(original, releases=[dict(original["releases"][0], **changes)]))
                self.rejected(error)
                self.assertEqual(self.state()["writes"], original["writes"])
                self.assert_draft_only()

    def test_wrong_upload_digest_is_rejected_without_replacement(self):
        self.rejected("digest", fault="corrupt upload")
        self.assert_draft_only()
        writes = self.state()["writes"]
        self.rejected("digest")
        self.assertEqual(self.state()["writes"], writes)

    def test_corrupt_checksum_in_paged_remote_inventory_never_exposes_release(self):
        self.rejected("SHA256SUMS", fault="corrupt inventory")
        self.assert_draft_only()

    def test_incomplete_or_conflicting_public_assets_are_not_repaired(self):
        self.success()
        original = self.state()
        release = original["releases"][0]
        for assets, error in [([a for a in release["assets"] if a["name"] != "SHA256SUMS"], "SHA256SUMS"),
                              (release["assets"] + [dict(name="extra.txt")], "extra.txt"),
                              (release["assets"] + [release["assets"][0]], "duplicate"),
                              ([dict(a, state="starter") if a["name"] == self.apk else a for a in release["assets"]], self.apk),
                              ([dict(a, size=0) if a["name"] == self.apk else a for a in release["assets"]], self.apk),
                              ([dict(a, digest=None) if a["name"] == self.apk else a for a in release["assets"]], self.apk)]:
            with self.subTest(error=error):
                self.store(dict(original, releases=[dict(release, assets=assets)]))
                self.rejected(error)
                self.assertEqual(self.state()["writes"], original["writes"])
        self.store(original)
        git(self.remote, "tag", "-d", self.tag)
        self.rejected("missing its live tag")
        self.assertEqual(self.state()["writes"], original["writes"])


if __name__ == "__main__":
    if sys.argv[1:2] == ["api"]:
        gh_fixture()
    else:
        unittest.main()
