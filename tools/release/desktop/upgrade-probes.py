"""Behavior probes for the disposable installed Mac app; no global input."""

import hashlib
import plistlib
import time


FIRST, SECOND, STABLE = "0.1.0-beta.1", "0.1.0-beta.2", "0.1.0"
GITHUB = "https://github.com/vicrdguez/tau-app/releases/"
LATEST = GITHUB + "latest/download/update-darwin-arm64.json"
LIST = "https://api.github.com/repos/vicrdguez/tau-app/releases?per_page=100&page=1"
CANARY = b"# Offline upgrade profile canary\n"


def require(ok, why):
    if not ok:
        raise RuntimeError(why)


def until(read, why, seconds=20):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if result := read():
            return result
        time.sleep(0.1)
    raise RuntimeError(why)


def journey(run):
    """Drive the same Settings controls a user does, including Relaunch."""
    def key(name):
        run.ui("key", name, "--settle")

    def find(label, detail=""):
        def row():
            for line in run.ui("snapshot", "--full").splitlines():
                if f'] "{label}"' in line and detail in line and " offscreen" not in line:
                    return line.split()[0]
            return None
        return until(row, f"Settings did not show {label!r} with {detail!r}")

    def select(label, detail=""):
        find(label, detail)
        key("Enter")

    def filter_to(label):
        key("Cmd+A")
        run.ui("type", label, "--settle")

    def see(label, detail):
        filter_to(label)
        find(label, detail)

    def action(label, detail=""):
        filter_to(label)
        select(label, detail)

    def settings():
        key("Escape")  # The unpaired window starts in the address field's Insert mode.
        key("Cmd+,")
        find("Filter settings")

    def bundle(version):
        info = plistlib.loads((run.app / "Contents/Info.plist").read_bytes())
        require(info["CFBundleVersion"] == str(101 + (FIRST, SECOND, STABLE).index(version)),
                f"Installed bundle build number did not match {version}")
        run.command("/usr/bin/diff", "-qr", run.expected[version], run.app)
        run.command("/usr/bin/codesign", "--verify", "--deep", "--strict", run.app)

    def request(status, url):
        require(f"{status} {url}" in run.requests().splitlines(), f"Expected fixture HTTP {status} {url}")

    def preferences(channel):
        see("Channel", channel)
        see("Automatic checks", "Off")
        see("Automatic installation", "Off")
        see("theme", "ember-light")
        require((run.profile / "client.toml").read_bytes() == CANARY, "Profile canary changed")

    def archive_url(version):
        return GITHUB + f"download/v{version}/tau-app-{version}-darwin-arm64.tar.gz"

    def upgrade(old, new):
        before = run.pid()
        action("Install update", new)
        see("Relaunch", "Installed " + new)
        request(200, archive_url(new))
        bundle(old)  # MyGo stages the Mac swap until the running app exits.
        # Don't ask automation to settle a window this action is closing.
        run.ui("key", "Enter")
        after = run.attach(previous=before)
        settings()
        see("Installed version", new)
        bundle(new)
        preferences("Beta")
        print(f"Installed and relaunched {old} -> {new}: PID {before} -> {after}; "
              "packaged bundle, ad-hoc signature, preferences and profile canary verified", flush=True)

    bundle(FIRST)
    settings()
    see("Installed version", FIRST)
    preferences("Stable")
    action("Check now")
    find("Check now", "Could not check for updates")
    request(404, LATEST)
    require(LIST not in run.requests(), "Stable unexpectedly queried the Beta list")
    print("Stable bootstrap: Latest returned 404; UI showed failed check and stayed Stable", flush=True)

    action("Channel", "Stable")
    see("Channel", "Beta")
    action("Check now")
    find("Check now", "Update available · " + SECOND)
    request(200, LIST)
    request(200, GITHUB + f"download/v{SECOND}/update-darwin-arm64.json")
    bundle(FIRST)  # The offer did not auto-install.
    require(archive_url(SECOND) not in run.requests(), "Downloaded an archive without consent")

    original = run.archive(SECOND).read_bytes()
    require(original[:3] == b"\x1f\x8b\x08", "Expected a gzip update archive")
    # Change one gzip timestamp byte. The payload still decompresses and its
    # byte count is identical, but the original Ed25519 signature is invalid.
    tampered = run.work / "tampered.tar.gz"
    tampered.write_bytes(original[:4] + bytes([original[4] ^ 1]) + original[5:])
    run.publish(SECOND, replacement=tampered)
    action("Install update", SECOND)
    find("Could not install the update · Try Install update again")
    request(200, archive_url(SECOND))
    filter_to("Relaunch")
    run.ui("wait", "--text", 'No setting matches "Relaunch"', "--timeout", "5s")
    bundle(FIRST)
    print(f"Rejected same-size tamper ({hashlib.sha256(tampered.read_bytes()).hexdigest()}); "
          "no Relaunch offered and initial bundle unchanged", flush=True)

    run.publish(SECOND)
    upgrade(FIRST, SECOND)
    action("Check now")
    find("Check now", "Up to date")
    run.publish(STABLE)
    action("Check now")
    find("Check now", "Update available · " + STABLE)
    request(200, GITHUB + f"download/v{STABLE}/update-darwin-arm64.json")
    require(run.requests().splitlines().count(f"404 {LATEST}") == 1 and
            f"200 {LATEST}" not in run.requests(), "Beta did not stay on its release-list feed")
    upgrade(SECOND, STABLE)
    action("Check now")
    find("Check now", "Up to date")
