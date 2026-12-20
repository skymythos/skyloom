#!/bin/sh
# Claude Code invokes BROWSER with the native authorization URL as one argument.
set -eu
[ "$#" -eq 1 ]
umask 077
printf '%s' "$1" > "${FUSION_CLAUDE_AUTH_URL_FILE}.tmp"
mv -f "${FUSION_CLAUDE_AUTH_URL_FILE}.tmp" "$FUSION_CLAUDE_AUTH_URL_FILE"
