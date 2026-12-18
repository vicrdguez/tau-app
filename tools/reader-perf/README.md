# Mounted reader performance probe

See [measured results](RESULTS.md) for the baseline and candidate comparison.

Run from the tau-app root in `nix develop` on Apple Silicon macOS (the original
setup). Use the same shell, Go, `TAU_ASSETS`, and host build for both sides;
`lsof` is needed for the project probe. These opt-in overlays compile the real
app and mount it with the existing UI tester; ordinary `go test` ignores them.
Use only this disposable, faux-provider host. No installed Tau daemon, real
home, credentials, or external model is needed.

## Prepare a private run directory

Set `TAU_CHECKOUT` to a local checkout of [tau](https://github.com/vicrdguez/tau)
with the pinned commit and a `trunk` ref. The commands do not use its working
files or `HEAD`. Set `CANDIDATE` to the exact app revision to measure (default:
current commit). Run the blocks below in the same Bash shell.

```sh
set -euo pipefail
recipe="$PWD/tools/reader-perf"
tau=$(cd "${TAU_CHECKOUT:?Set TAU_CHECKOUT to the Tau checkout}" && pwd -P)
rev=6041b45f85fbce2c4864a5a004d2be8c5c7f93a7
host="git+file://$tau?rev=$rev&ref=trunk"
base=e0c679ed94c203d991278604568089c07d760cfe
candidate=$(git rev-parse "${CANDIDATE:-HEAD}^{commit}")
work=$(mktemp -d "${TMPDIR:-/tmp}/tau-reader-perf.XXXXXX")
echo "Run directory: $work"
probe="$work/probe"
mkdir -p "$probe/core/dist/test/host" "$work/base" "$work/candidate" "$work/logs"
cp "$recipe/run.mjs" "$recipe/trace.mjs" "$probe/"

runtime=$(nix build --no-link --print-out-paths --no-write-lock-file "$host#tau")/lib/tau
node=$(nix build --no-link --print-out-paths --no-write-lock-file --inputs-from "$host" nixpkgs#nodejs_24)/bin/node
ln -s "$runtime/node_modules" "$probe/node_modules"
ln -s "$runtime/core/dist/src" "$probe/core/dist/src"
cp "$runtime/package.json" "$probe/"
git -C "$tau" archive "$rev" tools/bench-link-{http,server}.mjs \
  tools/bench-projects-{client,server}.mjs core/test/host/helpers.ts | tar -x -C "$probe"
(cd "$probe"; "$node" --input-type=module <<'JS'
import { readFileSync as read, writeFileSync as write } from 'node:fs';
import ts from 'typescript';
write('core/dist/test/host/helpers.js', ts.transpileModule(read('core/test/host/helpers.ts', 'utf8'), {
  compilerOptions: { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext },
}).outputText);
const large = read('tools/bench-link-server.mjs', 'utf8');
write('tools/small.mjs', large.replace('i < 60', 'i < 6').replace('i === 59 ? 1_400_000 : 1600', '1600'));
write('tools/xl.mjs', large.replace('1_400_000', '5_440_000'));
JS
)

build() (
  cd "$work/$1"
  local mode=$2 pkg=$3
  "$node" -e 'console.log(JSON.stringify({Replace:{[process.argv[1]]:process.argv[2]}}))' \
    "$PWD/$pkg/reader_perf_test.go" "$recipe/$mode.go.txt" > "$mode.overlay.json"
  go test -overlay="$mode.overlay.json" -c "./$pkg" -o "$mode"
)
for side in base candidate; do
  sha=$base; if [ "$side" = candidate ]; then sha=$candidate; fi
  printf '%s\n' "$sha" > "$work/logs/$side.rev"
  git archive "$sha" | tar -x -C "$work/$side"
  build "$side" desktop internal/app
  build "$side" phone mobile
done
printf '%s\n' "$rev" > "$work/logs/host.rev"
```

## Run and check

`N=1` is a smoke pass, not a comparison. The default runs five trials per side,
interleaved base/candidate within each case. Each binary makes a fresh client
session; a case shares one seeded server, except live (the scripted reply is
consumed once, so each trial gets its own server). Keep the raw logs; record
machine load and versions and avoid other heavy work. Leave `TRACE` unset for timings.

```sh
unset TRACE
{ uname -sm; uptime; nproc; go version; "$node" --version; } > "$work/logs/environment"
run() { "$node" "$probe/run.mjs" "$@"; }
for kind in small large switch switch-xl projects reconnect; do
  run "$kind" "${N:-5}" "$work/base/desktop" "$work/candidate/desktop" > "$work/logs/desktop-$kind" 2>&1
done
for kind in small large; do
  run "$kind" "${N:-5}" "$work/base/phone" "$work/candidate/phone" > "$work/logs/phone-$kind" 2>&1
done
for ((i=0; i<${N:-5}; i++)); do
  for side in base candidate; do
    run live 1 "$work/$side/desktop"
  done
done > "$work/logs/desktop-live" 2>&1
```

- **Desktop reader:** `RESULT ready` is the full expected 1,600-character
  assistant answer intersecting the reader viewport in a real tester frame.
  Cold starts before mount, including session authentication but excluding fonts
  and profile/keymap setup. Switch starts at navigation from paired stub Home
  with the directory loaded and no prefetched chat. `live` and `six` are model
  milestones, not visible answers. Frames advance on real 16 ms ticks.
- **Phone:** `PHONE ready` runs from tap in Connected Home to the exact answer
  intersecting the transcript in an Idle frame, without stale/error text. This
  excludes connecting to Home. Neither surface measures OS compositor latency.
- **Link:** 20 ms each direction, 1,250 bytes/ms downstream **per connection**,
  no TLS, loss, or shared bottleneck. Small has six 1,600-character positions;
  large has 60 and a newer 1,400,000-character tool result after the expected
  answer. `switch-xl` changes only that result to 5,440,000 characters.
- **Loopback:** `projects`/`reconnect`/`live` check six selected records including
  the expected last record, live inbox, all 384 conversations and resolved empty
  faults across 32 projects. `RESULT global` is complete list data, not a Home
  paint. Reconnect checks client state after a 500 ms wait, not stamp reuse.
  `STREAM` checks the real Cmd+Enter submission receipt, increasing visible
  prefixes, and the intact Idle reply; keep time to first prefix, per-turn worst
  gap, and terminal time. `maxFrameUs` is worst measured desktop frame work, not
  a reply cadence measurement.

Require `PASS` and the expected `RESULT`, `PHONE`, `STREAM` or `RECONNECTED`
markers for each trial (live and reconnect also emit `RESULT`). Refusals,
timeouts, a missing/invisible answer, or incomplete lists are failures, not short
latencies. The command stops on error; keep failed logs and count failures.
Report median and range per matched case and a ratio of medians only when the
spread supports it. An overlay compile error means the recipe needs adapting to
that app revision; don't substitute a wire-only probe or weaken the frame checks.

For separate diagnostics:

```sh
TRACE=1 run large 1 "$work/base/desktop" "$work/candidate/desktop" > "$work/logs/trace-large" 2>&1
```

Trace shows request fields, status and write times relative to the v1 handshake;
body chunk lengths are server writes, not bytes received or lifetime SSE totals.
Use this to check that the intended work ran and investigate the limiter, not as
sample timing. Save the logs and remove `$work` when done.

## Supplemental checks (not automated here)

`COUNTERS` are cumulative request totals and host peak SSE streams **so far**;
use per-trial deltas, not raw totals. To test steady streams, keep the app mounted
and sample host `snapshot` IPC while settled (`streams`, not `peakStreams`).
Take snapshots before/after healthy reconnect, after more than the old 10 s idle
poll, and after a single `p022` rename is visible. Attribute list-read deltas to
those phases and use trace to check which project was read. A post-exit count
cannot establish steady streams, and a reconnect trial total includes cold reads.

For interaction under load, submit during discovery or drive 20 `p022` renames
from submit; require the final rename as well as the live reply checks. For
explicit expansion, wait until automatic reads settle, check no oversized body
was read, then time the load action/request to the exact tool kind and text held.
Report this separately from first-answer latency; holding a body is not painting it.
