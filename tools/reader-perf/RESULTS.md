# Mounted reader performance results

The correct answer appeared sooner in all five cases. Four medians met their
latency targets. The XL switch went from **4543.67 to 93.39 ms (48.65×)** and
missed the ≤90 ms stretch target.

| First correct answer in the viewport | Baseline, ms | Candidate, ms | Speedup | Median target |
| --- | ---: | ---: | ---: | ---: |
| Desktop cold, large | 1324.54 [1320.89–1340.89] | 135.18 [134.41–136.60] | 9.80× | ≤160 ms |
| Desktop cold, small | 184.36 [181.77–204.78] | 131.69 [121.57–132.33] | 1.40× | ≤160 ms |
| Desktop switch, large | 1292.48 [1283.91–1298.53] | 94.17 [93.07–95.93] | 13.72× | ≤100 ms |
| Phone tap from Home, large | 1286.44 [1266.85–1288.67] | 82.44 [68.85–97.18] | 15.61× | ≤100 ms |
| Desktop switch, XL | 4543.67 [4541.70–4558.71] | 93.39 [78.88–100.06] | 48.65× | ≤90 ms, missed |

Baseline `e0c679ed94c203d991278604568089c07d760cfe`, candidate
`c9717b48416b06070109932d37ece673d7e6db70`, same Tau host
`6041b45f85fbce2c4864a5a004d2be8c5c7f93a7`. Follow the [probe recipe](README.md)
with that `CANDIDATE`. The run used Darwin arm64, Go 1.27.3, and Node 24.22.1.
Values are median [min–max], five alternating trials per side and case with
zero failed timed app trials. Speedups divide the unrounded medians. The reader
cases use 40 ms round-trip delay and 10 Mbit/s downstream per connection. Cold
includes authentication. Switch starts at navigation from paired stub Home
without a prefetched chat. These are mounted tester frames on 16 ms ticks, not
physical display timings.

## The first frame replaces the large transfer

Desktop stream-live is a model milestone, not the answer. In the candidate,
the same sampled frame had live state and the answer in every desktop reader
trial.

| Desktop stream-live | Baseline, ms | Candidate, ms |
| --- | ---: | ---: |
| Cold, large | 108.50 [106.29–125.46] | 135.18 [134.41–136.60] |
| Cold, small | 108.89 [107.90–132.36] | 131.69 [121.57–132.33] |
| Switch, large | 79.36 [68.52–84.05] | 94.17 [93.07–95.93] |
| Switch, XL | 65.15 [61.78–79.23] | 93.39 [78.88–100.06] |

| Automatic reader traffic | Baseline, bytes | Candidate, bytes |
| --- | ---: | ---: |
| Desktop cold, large | 1,590,115 | 115,065 |
| Desktop cold, small | 22,952 | 11,741 |
| Phone tap from Home, large | 1,494,930 | 95,973 |
| Desktop switch, XL | 5,630,115 | 115,065 |

Each trace kept the client mounted for two seconds after the answer. Totals
sum the first `/v1/open` body write and automatic `/v1/history` writes,
including labels. They exclude later SSE writes, other endpoints, and HTTP
overhead. These are server writes, not bytes received. The baseline opened
live-only, then read a page with the answer and the tool result together.
At the configured rate, that page alone costs about 1128 ms to transfer for
large (1,409,928 bytes) or 4360 ms for XL (5,449,928 bytes). The candidate's
9,995-byte opening frame costs about 8 ms and already carries the answer in
six compact positions.

Explicit `LoadEntry` to the exact tool result held by the client took
1185.14 [1184.66–1201.91] ms for large and 4468.22 [4434.20–4486.18] ms for XL
(candidate only, five trials each). This measures loading, not painting the
body. A separate large trace showed one `/v1/history` request with both bounds
set to entry 84. Its 1,400,229-byte response is outside the automatic total.

### Why the XL switch missed

In five separate timestamped XL runs, the client dispatched `/v1/open`
9.5–18.0 ms after navigation began. It posted the first update at 62.7–72.8 ms,
before the tester tick that rendered the answer. Nine separate CPU profiles had
100 ms of samples under `App.Navigate`, 90 ms of them in `(*Map).checkBindings`
through the composer's first `defaultEditorKeys()` load. These are pooled CPU
samples, not per-switch wall time. The link round trip, synchronous mount, and
frame schedule remain after removing the large transfer.

A separate control changed only the overlay's pre-timer keymap setup from
`keys.Load(design.Keymap)` to `defaultEditorKeys()`, the shared keymap that
`MountRoot` uses. It avoids a second keymap load on first composer mount.
The large switch went from 1272.41 [1265.42–1284.03] to 85.66 [80.91–92.22] ms
(14.85×). The XL switch went from 4534.45 [4527.72–4565.78] to
89.07 [76.55–91.50] ms (50.91×), and its candidate range overlaps the
headline range. The control does not replace the headline fixture.

## The 32-project tradeoff

| Desktop loopback milestone | Baseline, ms | Candidate, ms |
| --- | ---: | ---: |
| Selected chat live with six correct records | 66.36 [64.64–80.62] | 50.98 [49.52–52.79] |
| All 384 conversations and resolved fault lists, from chat mount | 66.36 [64.64–122.90] | 172.28 [157.74–173.61] |
| All statuses and timelines, from Home mount | 83.64 [82.52–106.86] | 198.96 [181.87–218.03] |

These are state and readiness checks, not Home paint times. The candidate
completes the selected chat sooner, but bounds background list work at eight
slots and takes longer to finish the full pass. A mounted chat used three
steady and peak host streams, down from 34. Unchanged healthy reconnect read
zero conversation or fault lists, down from 64. At 11 s after reconnect, idle
read zero, down from 32 conversation reads. A single `p022` rename caused just
one conversation and one fault read, both for `p022`. The new name and current
lists registered after 96 ms in that diagnostic. The baseline saw the rename
after about 9.06 s on its broad poll.

Home has three **client timeline snapshot slots**, not a three-stream server
peak. The host peaked at 15–20 streams versus 33 before, with 6–10 still open
at readiness. A separate mounted check settled to two streams after canceled
snapshot streams had time to close.

## Live replies and typing

| Visible reply milestone, 32 projects | Baseline, ms | Candidate, ms |
| --- | ---: | ---: |
| Submit to first prefix, no renames | 68.22 [52.08–68.49] | 68.44 [66.97–68.57] |
| Worst gap per turn, no renames | 53.71 [50.51–54.80] | 51.95 [51.52–54.32] |
| Submit to intact Idle reply, no renames | 1371.46 [1349.48–1371.98] | 1369.08 [1367.68–1386.92] |
| Submit to first prefix, 20 renames | 68.32 [53.06–69.03] | 68.70 [68.56–71.72] |
| Worst gap per turn, 20 renames | 51.97 [49.62–53.65] | 53.92 [51.28–73.73] |
| Submit to intact Idle reply, 20 renames | 1368.93 [1349.51–1372.33] | 1385.01 [1367.05–1389.84] |

Each turn had a submission receipt and 32 increasing visible prefixes
(31 gaps). The burst also checked the final rename. All five candidate burst
runs submitted with discovery pending and zero conversation rows held. The
baseline held 60–384 rows and had finished discovery in two of five. Candidate
burst gaps before the last increment were all ≤51.3 ms. The 68.10 and 73.73 ms gaps
occurred at the last increment only. A separate trace saw 119-byte `/v1/open`
deltas about 42 ms apart, then a 41,253-byte update 6.2 ms after the last delta.
That does not establish what caused the long gaps. The eight-slot choice
(#293) was tuned for median behavior, not a per-gap guarantee. The worst
measured tester frame work per burst turn (`maxFrameUs` converted to ms) was
6.70 [6.07–9.22] before and 7.79 [6.72–10.77] after. That measures frame work,
not gaps between prefixes.

A separate typing run started the 20 renames as the tester typed `speed reply`
one character per 16 ms tick. Candidate typing began at 50.07 [49.91–56.62] ms
with discovery pending (zero of 384 rows), versus 98.17 [97.94–132.46] ms with
all rows on the baseline. The slowest synchronous `Type` call per turn rose
from 0.35 [0.34–0.73] to 1.10 [1.03–1.16] ms. All turns verified the exact
committed input and final rename. This is tester call time, not key-to-display
latency.

## Reproduce the supplemental checks

Use copies of the README overlays with the same fixtures. Keep traced or
profiled runs separate from timing samples.

- For byte totals, hold the mounted tester two seconds after `ready` with
  `TRACE=1`. Per trial, sum the first `/v1/open` write and all automatic
  `/v1/history` writes. Use `order` to separate descending pages from ascending
  labels. For explicit load, leave tracing off for timings. Wait for paging to
  finish and at least two seconds from start, then time `LoadEntry` until the
  kind and exact seeded text match. Check equal entry bounds in a separate trace.
- For the XL diagnostics, log timestamps around `Navigate`, open dispatch,
  first update post, and the tester frame. Collect one `-test.cpuprofile` file
  per trial and combine with `go tool pprof -top -focus=Navigate desktop *.pprof`.
  Run the keymap control separately on both revisions with the one pre-timer
  substitution above.
- For Home, mount `NewListPlaces` on the 32-project fixture. Require all list
  receipts and all 32 timelines, with current stamps on the candidate. Sample
  host `snapshot` at readiness and again after at least a second while mounted.
  For chat steady state, sample at completion, 500 ms after healthy reconnect,
  at 11 s idle, and after the isolated `p022` rename is current. Compare request
  deltas and check the project in the trace.
- For the burst, start 20 sequential authenticated `p022` renames while
  submitting the live prompt. Record held rows at submit and preserve each
  visible gap. For typing, start the renames before the first character. Time
  each synchronous `Type` call, take the slowest of the 11 calls in each turn,
  and require the committed prompt and the final rename `burst19`.

Separate from perf, lint and Go checks passed on the measured candidate. Real
client journeys for reconnect, compact history, and summaries passed on the
pinned host and old-v1 host `8071964fc7c06f2a4c9922c4b68c67c3e64be40c`. The
native reader journeys passed. Three native Home/list paint checks timed out
on both revisions with the platform window unfocused.
