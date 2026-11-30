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
	if ! reply=$(jq -ers '
		select(length == 1) | .[] | objects
		| if has("result") and (has("refused") | not) then
			.result.items | arrays | length | "result:\(.)"
		  elif has("refused") and (has("result") | not) then
			.refused.code | strings | "refused:\(.)"
		  else empty end
	' "$tmp/reply.json" 2>/dev/null); then
		echo "metrics-size.sh: $1 returned an invalid reply (HTTP $status)" >&2
		return 1
	fi
	if [ "$1" = metrics ]; then
		printf '%s\t%s\n' "${reply#*:}" "${stats#*$'\t'}"
	elif [[ $reply == refused:* ]]; then
		echo "metrics-size.sh: $1 refused (HTTP $status): ${reply#refused:}" >&2
		return 1
	fi
}

call telemetry '{}'
metrics=${TAU_METRICS:-$(jq -r '.result.items[].schema.metrics // {} | keys[]' "$tmp/reply.json" | sort -u)}
if [ $# -eq 0 ]; then
	call projects '{}'
	projects=$(jq -r '.result.items[].project' "$tmp/reply.json")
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
