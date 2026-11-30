#!/usr/bin/env bash
# The size of a `metrics` reply per project, metric and range: the measurement that decides whether charts may
# look back further than 7 days (design/open-questions.md §3.1).
#
# usage: metrics-size.sh URL [PROJECT ...]
#   URL      the server as the app connects to it, for example https://tau.example.ts.net
#   PROJECT  the projects to measure (default: every project on the server)
#
# env:
#   TAU_TOKEN    a device token (default: the token the app saved in this Mac's Keychain for URL)
#   TAU_METRICS  the metric names to measure, space-separated (default: every metric the server's schemas
#                declare; a metric with no schema can't be listed, so name it here)
#
# Prints tab-separated lines: project, metric, range, rows (or the refusal code), bytes, seconds.
# Calls may take up to 120 s, past the app's 20 s, so a reply too big for the app is still measured.
set -euo pipefail

url=${1:?usage: metrics-size.sh URL [PROJECT ...]}
url=${url%/}
shift
token=${TAU_TOKEN:-$(security find-generic-password -s "tau $url" -a "device token" -w)}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

call() {
	curl -sS --max-time 120 -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
		-d "$2" -o "$tmp/reply.json" -w '%{size_download}\t%{time_total}' "$url/v1/$1"
}
rows() {
	jq -r 'if .result then (.result.items | length) else .refused.code end' "$tmp/reply.json"
}

call telemetry '{}' >/dev/null
if ! jq -e .result "$tmp/reply.json" >/dev/null; then
	echo "metrics-size.sh: $url/v1/telemetry did not answer: $(cat "$tmp/reply.json")" >&2
	exit 1
fi
metrics=${TAU_METRICS:-$(jq -r '.result.items[].schema.metrics // {} | keys[]' "$tmp/reply.json" | sort -u)}
if [ $# -eq 0 ]; then
	call projects '{}' >/dev/null
	while IFS= read -r project; do
		set -- "$@" "$project"
	done < <(jq -r '.result.items[].project' "$tmp/reply.json")
fi

now=$(($(date +%s) * 1000))
printf 'project\tmetric\trange\trows\tbytes\tseconds\n'
for project in "$@"; do
	for metric in $metrics; do
		for range in 1h:3600000 24h:86400000 7d:604800000 30d:2592000000 90d:7776000000; do
			body=$(jq -nc --arg p "$project" --arg n "$metric" --argjson s $((now - ${range#*:})) \
				'{project: $p, name: $n, startMin: $s}')
			size=$(call metrics "$body")
			printf '%s\t%s\t%s\t%s\t%s\n' "$project" "$metric" "${range%%:*}" "$(rows)" "$size"
		done
	done
done
