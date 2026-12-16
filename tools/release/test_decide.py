"""CLI contracts with a disposable Git remote and a fixture GitHub REST endpoint."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("decide.py").resolve()
REPO = "vicrdguez/tau-app"
STAMP = "2026-01-02T00:00:00Z"


def release(version, number, sha, *, draft=False, prerelease=None):
    marker = json.dumps(dict(sha=sha, run_id=1000 + number, run_number=number))
    return dict(
        id=number, tag_name=f"v{version}", draft=draft, target_commitish=sha,
        prerelease="-beta." in version if prerelease is None else prerelease,
        body=f"Notes\n\n<!-- tau-release: {marker} -->\n",
        assets=[] if draft else [dict(name=f"tau-phone-{version}-{100 + number}.apk")],
        published_at=None if draft else STAMP,
    )


class ReleaseDecision(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.root = Path(tmp.name)
        cls.writer = cls.root / "writer"
        cls.writer.mkdir()
        cls.git(cls.writer, "init", "-q", "-b", "main")
        cls.git(cls.writer, "config", "user.name", "Test")
        cls.git(cls.writer, "config", "user.email", "test@example.invalid")
        cls.main = cls.commit("promotion")
        cls.git(cls.writer, "switch", "-qc", "trunk")
        cls.old = cls.commit("first push")
        cls.tip = cls.commit("queued behind first push")
        cls.tag("v0.0.9", cls.main)
        cls.tag("v0.1.0", cls.main, "-a", "-m", "annotated release")
        cls.tag("v0.2.0", cls.main, "-a", "-m", "annotated release")
        cls.tag("v1.0.0", cls.tip)
        cls.tag("v01.0.0", cls.main)
        cls.tag("v3.0.0", cls.main)  # lightweight stable tag
        cls.tag("v0.1.0-beta.11", cls.tip)  # existing bare tag, wrong commit for old push
        cls.tag("v0.1.0-beta.12", cls.old)
        cls.git(cls.writer, "switch", "-qc", "workflow-change")
        workflow = cls.writer / ".github/workflows/new.yml"
        workflow.parent.mkdir(parents=True)
        workflow.write_text("new workflow\n")
        cls.git(cls.writer, "add", ".github")
        cls.workflow_change = cls.commit("changes workflow relative to main")
        cls.git(cls.writer, "switch", "-q", "trunk")
        cls.remote = cls.root / "remote.git"
        cls.git(cls.writer, "clone", "-q", "--bare", str(cls.writer), str(cls.remote))
        cls.bin = cls.root / "bin"
        cls.bin.mkdir()
        gh = cls.bin / "gh"
        gh.write_text(f"#!{sys.executable}\n" + '''
import json, os, sys
assert os.environ["GH_TOKEN"] == "fixture-only"
assert sys.argv[1:4] == ["api", "--hostname", "github.com"], sys.argv
args = set(sys.argv[4:])
if "repos/vicrdguez/tau-app/releases?per_page=100" in args:
    assert args == {"repos/vicrdguez/tau-app/releases?per_page=100", "--paginate", "--slurp"}, args
    if os.environ.get("FIXTURE_API_FAILURE"):
        sys.exit("fixture HTTP 503")
    print(os.environ["FIXTURE_PAGES"])
else:
    assert len(args) == 1 and args.pop().startswith("repos/vicrdguez/tau-app/actions/runs/"), sys.argv
    print(os.environ["FIXTURE_RUN"])
''')
        gh.chmod(0o755)

    @staticmethod
    def git(path, *args):
        return subprocess.check_output(["git", *args], cwd=path, text=True).strip()

    @classmethod
    def commit(cls, message):
        cls.git(cls.writer, "commit", "-qm", message, "--allow-empty")
        return cls.git(cls.writer, "rev-parse", "HEAD")

    @classmethod
    def tag(cls, name, sha, *options):
        cls.git(cls.writer, "tag", *options, name, sha)

    def setUp(self):
        tmp = tempfile.TemporaryDirectory(dir=self.root)
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.git(self.work, "clone", "-q", "--no-local", str(self.remote), ".")

    def run_decision(self, *, number=7, sha=None, tag=None, pages=None, event=None, env=None,
                     expect=None, after=None, checkout=None):
        sha = sha or (self.main if tag else self.old)
        self.git(self.work, "checkout", "-q", "--detach", checkout or sha)
        ref = f"refs/tags/{tag}" if tag else "refs/heads/trunk"
        payload = dict(ref=ref, after=after or sha, deleted=False, forced=False,
                       repository=dict(full_name=REPO), sender=dict(type="User", login="owner"))
        payload.update(event or {})
        event_path = self.work / "event.json"
        event_path.write_text(json.dumps(payload))
        outputs = self.work / "out"
        outputs.unlink(missing_ok=True)
        run_env = dict(os.environ, PATH=f"{self.bin}:{os.environ['PATH']}", GH_TOKEN="fixture-only",
                       TAU_RELEASES="true", GITHUB_EVENT_NAME="push", GITHUB_REPOSITORY=REPO,
                       GITHUB_EVENT_PATH=str(event_path), GITHUB_REF=ref, GITHUB_SHA=sha,
                       GITHUB_REF_PROTECTED="true", GITHUB_RUN_NUMBER=str(number),
                       GITHUB_RUN_ID=str(1000 + number), GITHUB_RUN_ATTEMPT="1",
                       GITHUB_OUTPUT=str(outputs), FIXTURE_RUN=json.dumps(dict(created_at=STAMP)),
                       FIXTURE_PAGES=json.dumps([[]] if pages is None else pages))
        run_env.update(env or {})
        args = [sys.executable, str(SCRIPT)]
        if expect is not None:
            args += ["--expect", expect]
        result = subprocess.run(args, cwd=self.work, env=run_env, text=True, capture_output=True)
        if result.returncode:
            self.assertFalse(outputs.exists(), "rejected run exported job outputs")
            return result
        self.assertTrue(outputs.exists(), "successful run did not export outputs")
        return dict(line.split("=", 1) for line in outputs.read_text().splitlines())

    def rejected(self, diagnostic, **kwargs):
        result = self.run_decision(**kwargs)
        self.assertIsInstance(result, subprocess.CompletedProcess, result)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(diagnostic, result.stderr)
        self.assertNotIn("Traceback", result.stderr)

    def test_bootstrap_uses_event_sha_not_fresh_trunk_tip(self):
        out = self.run_decision()
        self.assertEqual(out["status"], "new")
        self.assertEqual(out["release_id"], "")
        identity = dict(sha=self.old, channel="beta", version="0.1.0-beta.7",
                        tag="v0.1.0-beta.7", run_id=1007, run_number=7, version_code=107,
                        apk_name="tau-phone-0.1.0-beta.7-107.apk")
        self.assertEqual(json.loads(out["identity"]), identity)
        for key, value in identity.items():
            self.assertEqual(out[key], str(value))
        marker = out["release_marker"]
        self.assertTrue(marker.startswith("<!-- tau-release: "))
        self.assertTrue(marker.endswith(" -->"))
        self.assertEqual(json.loads(marker[len("<!-- tau-release: "):-4]),
                         dict(sha=self.old, run_id=1007, run_number=7))

    def test_find_stable_on_second_page_and_skip_abandoned_draft_and_numbers(self):
        abandoned = release("99.0.0-beta.999", 999, self.tip, draft=True)
        abandoned["body"] = None
        pages = [[release("0.2.1-beta.5", 5, self.old), abandoned],
                 [release("0.2.0", 2, self.main)]]
        out = self.run_decision(pages=pages, sha=self.tip)
        self.assertEqual((out["version"], out["version_code"]), ("0.2.1-beta.7", "107"))

    def test_stable_can_trail_beta_source_and_supersede_bootstrap(self):
        tag_object = self.git(self.work, "rev-parse", "refs/tags/v0.1.0")
        self.assertNotEqual(tag_object, self.main)
        out = self.run_decision(tag="v0.1.0", after=tag_object,
                                pages=[[release("0.1.0-beta.6", 6, self.tip)]])
        self.assertEqual((out["sha"], out["channel"], out["version"], out["apk_name"]),
                         (self.main, "stable", "0.1.0", "tau-phone-0.1.0-107.apk"))
        self.assertEqual(self.run_decision(tag="v3.0.0")["version"], "3.0.0")
        self.assertEqual(self.run_decision(tag="v0.1.0", after=tag_object,
                                           env={"GITHUB_SHA": tag_object})["sha"], self.main)

    def test_both_semver_and_android_code_must_increase(self):
        self.rejected("versionCode", pages=[[release("0.1.0-beta.10", 10, self.tip)]])
        self.rejected("SemVer", tag="v0.1.0", pages=[[release("0.2.0", 6, self.main)]])
        self.rejected("SemVer", tag="v0.0.9")
        self.rejected("versionCode", number=2_099_999_901)
        self.assertEqual(self.run_decision(number=2_099_999_900)["version_code"], "2100000000")

    def test_beta_cannot_republish_older_or_same_source_under_higher_number(self):
        self.rejected("advance", pages=[[release("0.1.0-beta.6", 6, self.tip)]])
        self.rejected("advance", pages=[[release("0.1.0-beta.6", 6, self.old)]])

    def test_rerun_same_identity_and_reconcile_exact_draft(self):
        first = self.run_decision()
        draft = release("0.1.0-beta.7", 7, self.old, draft=True)
        retry = self.run_decision(pages=[[draft]], env={"GITHUB_RUN_ATTEMPT": "2"},
                                  expect=first["identity"])
        self.assertEqual(retry["identity"], first["identity"])
        self.assertEqual((retry["status"], retry["release_id"]), ("draft", "7"))
        self.assertEqual(self.run_decision(env={"GITHUB_RUN_ATTEMPT": "2"})["identity"], first["identity"])
        # Stable drafts have no APK yet; the body identifies their run and source.
        stable = release("3.0.0", 7, self.main, draft=True)
        self.assertEqual(self.run_decision(tag="v3.0.0", pages=[[stable]])["status"], "draft")

    def test_stale_retry_cannot_adopt_new_stable_core(self):
        pages = [[release("0.2.0", 3, self.main)]]
        first = self.run_decision()["identity"]
        self.rejected("newer stable", pages=pages, env={"GITHUB_RUN_ATTEMPT": "2"})
        self.rejected("identity changed", pages=pages, expect=first)
        self.rejected("SemVer", pages=[pages[0] + [release("0.1.0-beta.7", 7, self.old, draft=True)]])
        run = json.dumps(dict(created_at="2026-01-03T00:00:00Z"))
        out = self.run_decision(pages=pages, env={"GITHUB_RUN_ATTEMPT": "2", "FIXTURE_RUN": run})
        self.assertEqual(out["version"], "0.2.1-beta.7")

    def test_published_retry_is_noop_with_original_identity_even_after_newer_stable(self):
        published = release("0.1.0-beta.12", 12, self.old)
        stable = release("0.1.0", 14, self.main)
        out = self.run_decision(number=12, pages=[[stable], [published]], env={"GITHUB_RUN_ATTEMPT": "2"})
        self.assertEqual((out["status"], out["tag"], out["release_id"]),
                         ("published", "v0.1.0-beta.12", "12"))
        self.rejected("live tag", pages=[[release("0.1.0-beta.7", 7, self.old)]])

    def test_conflicting_drafts_and_bare_tag_block_only_matching_attempt(self):
        for draft, expected in [
            (release("0.1.0-beta.7", 7, self.tip, draft=True), "conflicts"),
            (release("0.1.0-beta.7", 8, self.old, draft=True), "conflicts"),
            (release("0.1.0-beta.7", 7, self.old, draft=True, prerelease=False), "prerelease"),
            (dict(release("0.1.0-beta.7", 7, self.old, draft=True), target_commitish="main"), "target_commitish"),
        ]:
            with self.subTest(draft=draft):
                self.rejected(expected, pages=[[draft]])
        broken = dict(release("0.1.0-beta.7", 7, self.old, draft=True), body=None)
        self.rejected("release marker", pages=[[broken]])
        draft = release("0.1.0-beta.7", 7, self.old, draft=True)
        self.rejected("multiple releases", pages=[[draft], [dict(draft, id=700)]])
        for number in (11, 12):  # even a matching bare tag does not prove release ownership
            self.rejected("live tag", number=number)

    def test_untrusted_event_inputs_fail_before_api_use(self):
        for key, value, error in [
            ("TAU_RELEASES", "True", "TAU_RELEASES"),
            ("GITHUB_EVENT_NAME", "pull_request", "push"),
            ("GITHUB_REPOSITORY", "fork/tau-app", "repository"),
            ("GITHUB_REF_PROTECTED", "false", "protected"),
            ("GITHUB_REF", "refs/heads/main", "ref"),
            ("GITHUB_RUN_NUMBER", "07", "run_number"),
            ("GITHUB_SHA", "HEAD", "SHA"),
        ]:
            with self.subTest(key=key):
                self.rejected(error, env={key: value, "FIXTURE_API_FAILURE": "1"})
        for event in [dict(forced=True), dict(deleted=True), dict(forced="false")]:
            self.rejected("forced or deleted", event=event, env={"FIXTURE_API_FAILURE": "1"})
        self.rejected("repository", event={"repository": {"full_name": "fork/tau-app"}})
        self.rejected("human", tag="v0.1.0", event={"sender": {"type": "Bot", "login": "ci[bot]"}})
        self.rejected("canonical", tag="v01.0.0")
        self.rejected("canonical", tag="v0.1.0-beta.12", sha=self.old)
        self.rejected("event SHA", after=self.tip)
        self.rejected("checkout", checkout=self.tip)

    def test_live_git_source_checks_use_remote_not_cached_refs(self):
        self.rejected("ancestor of main", tag="v1.0.0", sha=self.tip)
        self.rejected("event SHA", tag="v0.2.0", after=self.tip)
        self.rejected("live tag", tag="v0.2.0", sha=self.tip)
        self.rejected("ancestor of trunk", sha=self.workflow_change)
        # Move only the disposable remote trunk past a workflow change after making the clone.
        self.git(self.remote, "update-ref", "refs/heads/trunk", self.workflow_change)
        try:
            self.rejected("human promotion", sha=self.workflow_change)
        finally:
            self.git(self.remote, "update-ref", "refs/heads/trunk", self.tip)
        # The clone still has v3.0.0, but a deleted live ref must not authorize signing.
        self.git(self.remote, "tag", "-d", "v3.0.0")
        try:
            self.rejected("live tag", tag="v3.0.0")
        finally:
            self.git(self.remote, "tag", "v3.0.0", self.main)

    def test_malformed_or_incomplete_public_history_fails_closed(self):
        good = release("0.2.0", 2, self.main)
        for pages, error in [
            ([], "release pages"), ([None], "release pages"), ([[None]], "release entry"),
            ([[dict(good, draft="false")]], "draft"), ([[dict(good, id=True)]], "release id"),
            ([[dict(good, body="manual release")]], "release marker"),
            ([[dict(good, tag_name="v0.02.0")]], "canonical"),
            ([[dict(good, published_at=None)]], "published_at"),
            ([[dict(good, assets=[])]], "expected APK"),
            ([[good, release("0.1.0", 3, self.main)]], "publication order"),
            ([[good, dict(release("0.3.0", 2, self.main), id=3)]], "publication order"),
            ([[good, dict(release("0.3.0", 3, self.main), id=2)]], "multiple releases"),
        ]:
            with self.subTest(pages=pages):
                self.rejected(error, pages=pages)
        self.rejected("fixture HTTP 503", env={"FIXTURE_API_FAILURE": "1"})
        self.rejected("invalid JSON", env={"FIXTURE_PAGES": "not json"})
        self.rejected("GH_TOKEN", env={"GH_TOKEN": ""})


if __name__ == "__main__":
    unittest.main()
