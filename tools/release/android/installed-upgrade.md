# Rehearse an installed Android upgrade offline

Use a new Android 36 ARM64 AVD on Apple Silicon and a disposable Tau server.
Do not use a real phone, an existing AVD, production signing credentials, or a
GitHub release. The three APKs come from the same clean checkout. This tests
Android's in-place install and Tau's local data, not the release feed or browser
installer.

## Build three signed APKs

Work from the repo root in a clean Bash session. Set `JAVA_HOME` to JDK 21,
`SDK` to the local SDK with the emulator and default API 36 ARM64 image, and
`TAU_BIN` to a cached Tau server binary compatible with this checkout. Use a
private build home and disposable Go and Gradle caches. For an offline host
build, seed those caches with the build dependencies from local copies first.
Do not copy a profile, Gradle properties, or credentials.

```bash
set +x
set -euo pipefail
umask 077
export JAVA_HOME
work=$(mktemp -d /tmp/tau-upgrade.XXXXXXXX)
mkdir -p "$work"/{build-home,go,go-build,gradle}
```

```bash
(
	export HOME="$work/build-home" ANDROID_USER_HOME="$work/build-home/.android"
	export GOPATH="$work/go" GOMODCACHE="$work/go/mod" GOCACHE="$work/go-build"
	export GRADLE_USER_HOME="$work/gradle"
	export JAVA_TOOL_OPTIONS="-Duser.home=$HOME -Dorg.gradle.daemon=false"
	unset ANDROID_KEYSTORE ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD ANDROID_KEY_ALIAS ANDROID_CERT_SHA256
	trap 'rm -f "$work/release.jks"' EXIT
	export ANDROID_KEY_ALIAS=tau-offline-upgrade
	ANDROID_KEYSTORE_PASSWORD=$(openssl rand -hex 18)
	ANDROID_KEY_PASSWORD=$(openssl rand -hex 18)
	export ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD
	"$JAVA_HOME/bin/keytool" -genkeypair -storetype JKS -keystore "$work/release.jks" \
		-dname 'CN=Tau Disposable Offline Upgrade' -keyalg RSA -keysize 2048 -validity 2 \
		-alias "$ANDROID_KEY_ALIAS" -storepass:env ANDROID_KEYSTORE_PASSWORD -keypass:env ANDROID_KEY_PASSWORD
	ANDROID_KEYSTORE=$(base64 < "$work/release.jks")
	ANDROID_CERT_SHA256=$("$JAVA_HOME/bin/keytool" -exportcert -keystore "$work/release.jks" \
		-alias "$ANDROID_KEY_ALIAS" -storepass:env ANDROID_KEYSTORE_PASSWORD \
		| openssl x509 -inform DER -noout -fingerprint -sha256 | cut -d= -f2)
	export ANDROID_KEYSTORE ANDROID_CERT_SHA256
	rm "$work/release.jks"
	for spec in '0.1.0-beta.42 142' '0.1.0-beta.43 143' '0.1.0 144'; do
		read -r version code <<< "$spec"
		nix develop .#android -c bash tools/release/android/build.sh "$version" "$code" "$work/$code"
		shasum -a 256 "$work/$code/"*.apk
	done
)
```

Require `dev.tau.phone`, the requested versions, and one matching non-debug
signer in the build verification output. Stop if any build fails.

## Boot and isolate the AVD

Pick unused ports. The console port must be even, and the emulator reserves the
next port for its ADB transport. Use a separate ADB daemon. Never use unqualified
`adb` commands against the host's default daemon.

```bash
console=5584 adb_port=15038
serial=emulator-$console
if lsof -nP -iTCP:"$console" -iTCP:"$((console+1))" -iTCP:"$adb_port" -sTCP:LISTEN; then
	echo 'Choose unused console, transport, and ADB server ports.' >&2
	exit 1
fi
avd=${work##*/}
export ANDROID_HOME="$SDK" ANDROID_SDK_ROOT="$SDK"
export ANDROID_USER_HOME="$work/android-user" ANDROID_AVD_HOME="$work/avds"
export ANDROID_EMULATOR_HOME="$ANDROID_USER_HOME" ANDROID_ADB_SERVER_PORT="$adb_port"
export ANDROID_EMU_CRASH_REPORTING_DATABASE="$work/emulator-crash.db"
export ADB_SERVER_SOCKET="tcp:127.0.0.1:$adb_port"
unset ANDROID_ADB_SERVER_ADDRESS ADB_VENDOR_KEYS
mkdir -p "$ANDROID_USER_HOME" "$ANDROID_AVD_HOME" "$work/emulator-home" "$work/tmp"
adb="$SDK/platform-tools/adb"
bridge() { "$adb" "$@"; }
target() {
	[[ $(bridge devices | awk 'NR>1 && NF { print $1, $2 }') == "$serial device" ]] &&
		[[ $(bridge -s "$serial" emu avd name | tr -d '\r' | head -1) == "$avd" ]]
}
a() { target || { echo 'Wrong or unavailable AVD' >&2; return 1; }; bridge -s "$serial" "$@"; }
printf 'no\n' | HOME="$work/emulator-home" "$SDK/cmdline-tools/20.0/bin/avdmanager" create avd -n "$avd" \
	-k 'system-images;android-36;default;arm64-v8a' -d pixel_5
HOME="$work/emulator-home" env -u ADB_SERVER_SOCKET "$adb" -P "$adb_port" start-server
[[ -z $(bridge devices | awk 'NR>1 && NF') ]]
HOME="$work/emulator-home" TMPDIR="$work/tmp" "$SDK/emulator/emulator" -avd "$avd" \
	-port "$console" -no-snapshot -no-audio -no-boot-anim -no-metrics -show-kernel \
	-gpu swiftshader_indirect -http-proxy http://127.0.0.1:1 -dns-server 127.0.0.1 \
	> "$work/emulator.log" 2>&1 &
emulator_pid=$!
```

Wait for `target` to succeed and `a shell getprop sys.boot_completed` to print
`1`. Check that `a shell getprop ro.product.cpu.abi` prints `arm64-v8a`. If boot
stalls, inspect the kernel log. Retry only this disposable AVD after the builds
stop, never with a saved snapshot. For headless use, add `-no-window` and drive
the UI with `a shell input`; save screenshots with `a exec-out screencap -p`.

Disable radios and drop IPv4 and IPv6 traffic on every interface except loopback
before installing Tau. `adb root` is for the test image only. After the restart,
wait for `target` again before running the next guest command. Stop if any
isolation command fails or if `pm list packages` lists `dev.tau.phone`.

```bash
a shell 'svc wifi disable && svc data disable'
a root
# Wait for target before continuing.
a shell 'set -e; test "$(id -u)" = 0; iptables -I OUTPUT 1 ! -o lo -j DROP; ip6tables -I OUTPUT 1 ! -o lo -j DROP'
a shell 'iptables -S OUTPUT; ip6tables -S OUTPUT; settings get global wifi_on; settings get global mobile_data'
a shell pm list packages dev.tau.phone
```

Expect `-A OUTPUT ! -o lo -j DROP` as the first rule in each chain and two `0`s
for the radios. Repeat the rule check before each launch. Do not probe an
Internet address to test isolation.

## Pair and save an unsent draft

Start the server with a blank home and no inherited API keys. Wait for
`tau: listening on http://127.0.0.1:<port>` in `server.log`. Set `port` to that
number and check with `lsof` that this PID listens only on `127.0.0.1`.

```bash
mkdir -p "$work"/{server-home,pi,project}
tau() { env -i HOME="$work/server-home" PI_CODING_AGENT_DIR="$work/pi" PATH=/usr/bin:/bin "$TAU_BIN" "$@"; }
env -i HOME="$work/server-home" PI_CODING_AGENT_DIR="$work/pi" PATH=/usr/bin:/bin "$TAU_BIN" --port 0 \
	> "$work/server.log" 2>&1 &
server_pid=$!
```

Seed one empty project with a separate disposable device. The phone will pair
through the real UI with a different code. Do not echo the seed token.

```bash
url="http://127.0.0.1:$port"
seed=$(tau device pair upgrade-seed | awk '/^Pairing code: / {print $3}')
token=$(curl --noproxy '*' -fsS "$url/v1/pair" -H 'Content-Type: application/json' \
	-d "{\"code\":\"$seed\"}" | perl -ne 'print $1 if /"token":"([^"]+)"/')
test -n "$token"
curl --noproxy '*' -fsS "$url/v1/bind" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
	-d "{\"project\":\"upgrade-rehearsal\",\"workdir\":\"$work/project\",\"extensions\":[]}"
unset seed token
a reverse --no-rebind "tcp:$port" "tcp:$port"
a reverse --list
```

Check that the bind response names `upgrade-rehearsal` and that the single
reverse mapping points to the server port. A request to guest `127.0.0.1` on
that port can reach Tau (HTTP 401 without a token). The same request to the
emulator's host alias `10.0.2.2` must fail.

1. Run `a install "$work/142/tau-phone-0.1.0-beta.42-142.apk"`. Check installed
   metadata with `a shell dumpsys package dev.tau.phone` and check the installed
   `base.apk` SHA-256 at the path from `a shell pm path dev.tau.phone` against the
   build hash. Launch with `a shell am start -W -n dev.tau.phone/dev.mygo.MyGoActivity`.
2. Open **Updates** in the Pair header. Expect `0.1.0-beta.42`, **Stable**, and
   **Automatic checks** on. The launch check can fail offline. Turn automatic
   checks off, then select **Beta**. Capture the page.
3. Return to Pair. Run `tau device pair rehearsal-phone`. Enter `http://127.0.0.1:<port>`
   and the one-time code. Expect **Connected** and the empty `upgrade-rehearsal`
   project on Home. Capture Home.
4. Open **New conversation**. Type `Offline upgrade draft 142-to-144` in
   **First message**. Do not select a model, submit, or change projects. Capture
   the draft. Optionally record only the SHA-256 of `settings.toml`, `client.toml`,
   and the server-scoped `start.json` under
   `/data/user/0/dev.tau.phone/files/Tau/phone-profile`. Never read the token.

## Replace the APK twice

For each APK below, force-stop `dev.tau.phone`, check isolation, and run the
listed install. Do not clear data or uninstall, even if an install fails.

```bash
a install -r "$work/143/tau-phone-0.1.0-beta.43-143.apk"
# Verify the beta before installing the stable APK.
a install -r "$work/144/tau-phone-0.1.0-144.apk"
```

After each install, check `versionName`, `versionCode`, and the installed APK
hash again. Check that `firstInstallTime`, `appId`, and `dataDir` remain the same.
Cold-launch Tau. Home must show **Connected** and the same empty project without
another pairing code. Open **Updates** from Home. Expect the new version,
**Beta** selected, and automatic checks off, even on the stable build. Reopen
**New conversation** and check the exact unsent draft. Capture all three views.
If you recorded the profile hashes, compare all three without changing any
preferences or typing in the editor.

Remove the reverse mapping and shut down only this verified AVD (`a emu kill`).
If it never booted, stop only the emulator PID from this run. Stop the disposable
server PID and private ADB daemon (`bridge kill-server`). Check that their
listeners are gone. If the disposable Go module cache has read-only directories,
run `find "$work/go/mod" -type d -exec chmod u+w {} +` before removing `$work`.

## Recorded rehearsal

On `21eb37dfaa30552b1737990325d8db41436cbaf3`, all three installs passed on
Android 36 ARM64. The signed APK and installed `base.apk` hashes matched:

| Version | Code | APK SHA-256 |
| --- | --- | --- |
| `0.1.0-beta.42` | 142 | `ee96f57010235fe0de13731c00c8d8356b4d183799a3ffe51110be060aefd628` |
| `0.1.0-beta.43` | 143 | `ce130d0239880ac84fc73a745f8daaeb1b388c8db7fb03ebd9e5e6d64080871b` |
| `0.1.0` | 144 | `7b4f0d0bc1c49db729a77b87f20c2756a9794ca3cb22fd548b7f7c090b115970` |

The disposable signer SHA-256 was
`7e307e6075deef3c025bda1ab13ef36f99a3fe4d51d5248c2775e7b592008350`.
Both upgrades kept the same app ID and first install time. Screenshots showed
**Connected**, **Beta** with automatic checks off, and the exact unsent draft.
The three profile file hashes stayed the same. The server answered through
`adb reverse` and was unreachable through `10.0.2.2`. This run did not exercise
a real phone, GitHub, or the Android installer UI.
