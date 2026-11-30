#!/usr/bin/env bash
# The size of a `metrics` reply per project, metric and range: the measurement that decides whether charts may
# look back further than 7 days (design/open-questions.md §3.1).
#
# usage: metrics-size.sh URL [PROJECT ...]
#   URL      the server as the app connects to it, for example https://tau.example.ts.net
#   PROJECT  the projects to measure (default: every project on the server)
#
# Requires curl, jq and Node.js (for strict JSON decoding).
#
# env:
#   TAU_TOKEN    a device token (default: the token the app saved in this Mac's Keychain for URL)
#   TAU_METRICS  the metric names to measure, space-separated (default: every metric the server's schemas
#                declare; a metric with no schema can't be listed, so name it here)
#
# Prints tab-separated lines: project, metric, range, rows (or telemetry_unavailable), bytes, seconds.
# Trust the output only on exit 0. Every reply must be a JSON tau envelope. A telemetry result
# must have an items array of objects with a string source and an object schema. The schemas
# must declare at least one metric unless TAU_METRICS supplies names. A projects result must
# have an items array of objects with a string project. A metrics result must have an items
# array of objects. Only metrics may return telemetry_unavailable, which prints as a row.
# Any other refusal or invalid reply stops the run with exit 1 and names the call, HTTP status,
# and refusal code if present. Earlier rows from that run must not be used.
# Calls may take up to 120 s, past the app's 20 s, so a reply too big for the app is still measured.
set -euf -o pipefail

entered_url=${1:?usage: metrics-size.sh URL [PROJECT ...]}
shift
url=$entered_url
while [[ $url == */ ]]; do url=${url%/}; done
token=${TAU_TOKEN:-}
if [ -z "$token" ]; then
	if [ "$entered_url" != "$url" ]; then
		token=$(security find-generic-password -s "tau $entered_url" -a "device token" -w 2>/dev/null) || token=
	fi
	[ -n "$token" ] || token=$(security find-generic-password -s "tau $url" -a "device token" -w)
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

call() {
	local stats status reply
	if ! stats=$(curl -sS --max-time 120 -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
		-d "$2" -o "$tmp/reply.json" -w '%{http_code}\t%{size_download}\t%{time_total}' "$url/v1/$1"); then
		echo "metrics-size.sh: $1 failed (HTTP ${stats%%$'\t'*})" >&2
		return 1
	fi
	status=${stats%%$'\t'*}
	if ! reply=$(node - "$1" "$tmp/reply.json" "${TAU_METRICS:-}" 2>/dev/null <<-'JS'
		const [call, path, override] = process.argv.slice(2);
		const object = x => x !== null && typeof x === "object" && !Array.isArray(x);
		const string = x => typeof x === "string";
		const bytes = require("node:fs").readFileSync(path);
		const reply = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
		if (!object(reply)) process.exit(1);
		const code = reply.refused?.code;
		if (Object.keys(reply).length !== 1) {
			if (!string(code)) process.exit(1);
			console.log(`invalid: ${code}`);
		} else if (string(code)) {
			console.log(`refused:${code}`);
		} else {
			const items = reply.result?.items;
			if (!Array.isArray(items) || !items.every(object)) process.exit(1);
			if (call === "telemetry") {
				if (!items.every(({ source, schema }) => string(source) && object(schema) &&
					(schema.metrics === undefined || object(schema.metrics)))) process.exit(1);
				const names = override.match(/[^ \t\n]+/g) ??
					[...new Set(items.flatMap(({ schema }) => Object.keys(schema.metrics ?? {})))].sort();
				if (names.length === 0) process.exit(1);
				console.log(`result:${names.join("\n")}`);
			} else if (call === "projects") {
				if (!items.every(({ project }) => string(project))) process.exit(1);
				console.log(`result:${items.map(({ project }) => project).join("\n")}`);
			} else {
				console.log(`result:${items.length}`);
			}
		}
	JS
	); then
		reply=invalid
	fi
	case "$1:$reply" in
		metrics:result:*|metrics:refused:telemetry_unavailable)
			printf '%s\t%s\n' "${reply#*:}" "${stats#*$'\t'}" ;;
		*:result:*) printf '%s\n' "${reply#*:}" ;;
		*:refused:*)
			printf 'metrics-size.sh: %s refused (HTTP %s): %s\n' "$1" "$status" "${reply#*:}" >&2
			return 1 ;;
		*)
			printf 'metrics-size.sh: %s returned an invalid reply (HTTP %s)%s\n' "$1" "$status" "${reply#invalid}" >&2
			return 1 ;;
	esac
}

metrics=$(call telemetry '{}')
if [ $# -eq 0 ]; then
	projects=$(call projects '{}')
	while IFS= read -r project; do
		[ -n "$project" ] && set -- "$@" "$project"
	done <<< "$projects"
fi

now=$(($(date +%s) * 1000))
printf 'project\tmetric\trange\trows\tbytes\tseconds\n'
for project in "$@"; do
	for metric in $metrics; do
		for range in 1h:3600000 24h:86400000 7d:604800000 30d:2592000000 90d:7776000000; do
			body=$(jq -nc --arg p "$project" --arg n "$metric" --argjson s $((now - ${range#*:})) \
				'{project: $p, name: $n, startMin: $s}')
			measurement=$(call metrics "$body")
			printf '%s\t%s\t%s\t%s\n' "$project" "$metric" "${range%%:*}" "$measurement"
		done
	done
done
