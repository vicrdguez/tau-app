#!/usr/bin/env bash
# Production entry point. No alternate signing mode.
set +x
exec bash "$(dirname "$0")/package.sh" release "$@"
