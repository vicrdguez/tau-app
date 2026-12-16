#!/usr/bin/env python3
"""Offline installed-app upgrade rehearsal. Run from the repo root on arm64 Mac."""

import importlib.util
import json
import os
from pathlib import Path
import platform
import shutil
import signal
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("probes", HERE / "upgrade-probes.py")
probes = importlib.util.module_from_spec(spec)
spec.loader.exec_module(probes)

TARGET = "darwin-arm64"
MANIFEST = f"update-{TARGET}.json"
REPO = "vicrdguez/tau-app"


class Rehearsal:
    def __init__(self, root, work, revision, assets, modules):
        self.work = work
        self.root = root
        self.revision = revision
        self.assets = assets
        self.source = work / "source"
        self.app = work / "installed/tau.app"
        self.exe = self.app / "Contents/MacOS/tau"
        self.profile = work / "profile"
        self.socket = work / "app.sock"
        self.expected = {}
        for name in ("home", "tmp", "bin", "source", "profile", "installed", "mount"):
            (work / name).mkdir(mode=0o700)
        (work / "bin/xcrun").symlink_to("/usr/bin/xcrun")
        self.env = {
            "PATH": str(work / "bin") + ":" + os.environ["PATH"],
            "HOME": str(work / "home"), "TMPDIR": str(work / "tmp"),
            "GOENV": "off", "GOWORK": "off", "GOTOOLCHAIN": "local",
            "GOMODCACHE": modules, "GOFLAGS": "-mod=readonly", "CGO_ENABLED": "0",
            "GOPROXY": "off", "GOSUMDB": "off", "GOVCS": "*:off",
            "HTTPS_PROXY": "http://127.0.0.1:1", "HTTP_PROXY": "http://127.0.0.1:1",
        }

    def command(self, *args, **kwargs):
        return subprocess.check_output(args, env=self.env, timeout=300, text=True, **kwargs)

    def build(self):
        snapshot = self.work / "source.tar"
        subprocess.run(["git", "archive", "--output", snapshot, self.revision],
                       cwd=self.root, check=True, timeout=30)
        self.command("/usr/bin/tar", "-xf", snapshot, "-C", self.source)
        snapshot.unlink()
        shutil.copyfile(HERE / "upgrade-fixture.go.txt", self.source / "cmd/tau/upgrade_fixture.go")
        keys = self.work / "keys"
        self.command("go", "tool", "mygo", "keygen", "-o", keys, cwd=self.source)
        public = (keys / "mygo-update.pub").read_text().strip()
        self.command("go", "build", "-o", self.work / "automation",
                     "github.com/egoist/mygo/plugins/automation/cmd/mygo-automation", cwd=self.source)
        self.command("go", "build", "-o", self.work / "verify-update", "./tools/release/desktop", cwd=self.source)
        for code, version in enumerate((probes.FIRST, probes.SECOND, probes.STABLE), 101):
            print(f"Packaging {version} (CFBundleVersion {code}) from {self.revision}", flush=True)
            config = {
                "name": "tau", "slug": "tau-app", "identifier": "dev.tau.rehearsal." + self.work.name,
                "main": "./cmd/tau", "version": version,
                "icon": str(self.source / "brand/png/tau-icon-coral-1024.png"),
                "resources": [str(self.assets / name) for name in ("fonts", "icons")],
                "macos": {"signingIdentity": "-", "infoPlist": {
                    "CFBundleShortVersionString": version.split("-")[0], "CFBundleVersion": str(code),
                    "LSEnvironment": {"MYGO_AUTOMATION": str(self.socket)},
                }},
                "updates": {"publicKey": public, "privateKey": str(keys / "mygo-update.key"),
                            "github": REPO, "deltas": 0},
            }
            (self.source / "mygo.json").write_text(json.dumps(config))
            self.env.update(MYGO_INSPECTOR="1", MYGO_LDFLAGS=(
                f"-X tau/internal/app.releaseVersion={version} -X main.rehearsalDir={self.work}"))
            self.command("go", "tool", "mygo", "build", "-platform", "darwin/arm64",
                         "-o", self.work / version, self.source, cwd=self.source)
            self.env["MYGO_UPDATER_PUBLIC_KEY"] = public
            self.command(self.work / "verify-update", "verify", version, TARGET, self.archive(version).parent)
            unpacked = self.work / ("reference-" + version)
            unpacked.mkdir()
            self.command("/usr/bin/tar", "-xzf", self.archive(version), "-C", unpacked)
            self.expected[version] = unpacked / "tau.app"
        shutil.rmtree(keys)
        print("Verified all three update signatures; deleted disposable signing key", flush=True)

    def archive(self, version):
        return self.work / version / TARGET / f"tau-app-{version}-{TARGET}.tar.gz"

    def publish(self, newest, replacement=None):
        versions = [probes.SECOND, probes.FIRST]
        if newest == probes.STABLE:
            versions.insert(0, probes.STABLE)
        releases = self.work / (newest + "-list.json")
        releases.write_text(json.dumps([{"tag_name": "v" + v, "draft": False,
                                         "prerelease": "-" in v} for v in versions]))
        routes = {probes.LIST: str(releases)}
        for version in versions:
            prefix = probes.GITHUB + f"download/v{version}/"
            archive = self.archive(version)
            routes[prefix + MANIFEST] = str(archive.parent / MANIFEST)
            routes[prefix + archive.name] = str(replacement if replacement and version == newest else archive)
        if newest == probes.STABLE:
            routes[probes.LATEST] = str(self.archive(newest).parent / MANIFEST)
        next_routes = self.work / "next-routes.json"
        next_routes.write_text(json.dumps(routes))
        next_routes.replace(self.work / "routes.json")

    def install(self):
        mount = self.work / "mount"
        dmg = self.archive(probes.FIRST).parent / f"tau-app-{probes.FIRST}-arm64.dmg"
        self.command("/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-noautoopen",
                     "-mountpoint", mount, dmg)
        try:
            self.command("/usr/bin/ditto", mount / "tau.app", self.app)
        finally:
            self.command("/usr/bin/hdiutil", "detach", mount)
        (self.profile / "client.toml").write_bytes(probes.CANARY)
        (self.profile / "settings.toml").write_text('theme = "ember-light"\n[updates]\nautomatic = false\n')
        self.publish(probes.SECOND)
        self.command("/usr/bin/open", "-g", self.app)
        print(f"Installed initial app from the mounted DMG; PID {self.attach()}", flush=True)

    def pid(self):
        path = self.work / "pid"
        return int(path.read_text()) if path.is_file() else None

    def own_process(self, pid):
        if pid is None:
            return False
        ps = subprocess.run(["/bin/ps", "-p", str(pid), "-o", "comm="], capture_output=True, text=True, timeout=5)
        return ps.returncode == 0 and Path(ps.stdout.strip()) == self.exe

    def attach(self, previous=None):
        def ready():
            pid = self.pid()
            if pid == previous or not self.own_process(pid):
                return None
            try:
                windows = self.ui("open", "--socket", self.socket)
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                return None
            return pid if '[content] "tau"' in windows else None
        return probes.until(ready, "No automation window from the installed app (need a GUI session); "
                                   f"previous PID {previous}, fixture PID {self.pid()}", seconds=30)

    def ui(self, *args):
        return subprocess.check_output([self.work / "automation", *args], env=self.env,
                                       stderr=subprocess.STDOUT, text=True, timeout=8)

    def requests(self):
        path = self.work / "requests"
        return path.read_text() if path.exists() else ""

    def close(self):
        pid = self.pid()
        if self.own_process(pid):
            os.kill(pid, signal.SIGTERM)
            probes.until(lambda: not self.own_process(pid), "Fixture app would not exit", seconds=5)


def main():
    probes.require(platform.system() == "Darwin" and platform.machine() == "arm64", "Requires Apple Silicon macOS")
    root = Path.cwd()
    probes.require((root / "go.mod").is_file() and HERE.is_relative_to(root), "Run from the repository root")
    assets = Path(os.environ["TAU_ASSETS"]).resolve(strict=True)
    revision = subprocess.check_output(["git", "rev-parse", "--verify", "HEAD"], text=True).strip()
    env = {**os.environ, "GOENV": "off", "GOTOOLCHAIN": "local", "GOWORK": "off"}
    modules = subprocess.check_output(["go", "env", "GOMODCACHE"], text=True, env=env, timeout=5).strip()
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="tau-upgrade-", dir="/tmp") as directory:
        run = Rehearsal(root, Path(directory).resolve(), revision, assets, modules)
        try:
            run.build()
            run.install()
            probes.journey(run)
        except Exception as err:
            if isinstance(err, subprocess.CalledProcessError):
                print(err.stdout, file=sys.stderr)
            print(f"Offline requests:\n{run.requests()}", file=sys.stderr)
            if run.own_process(run.pid()):
                try:
                    print(run.ui("snapshot", "--full"), file=sys.stderr)
                except (subprocess.SubprocessError, OSError):
                    pass
            raise
        finally:
            run.close()
    print("Offline installed desktop upgrades passed; fixture artifacts removed", flush=True)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    main()
