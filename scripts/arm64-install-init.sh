#!/usr/bin/env bash
set -euo pipefail
fail() {
  printf '%s\n' "$1" >&2
  if [[ -n "${TRIM_TEMP_LOGFILE:-}" ]]; then printf '%s\n' "$1" >"$TRIM_TEMP_LOGFILE"; fi
  exit 1
}
arch=$(uname -m) || fail 'Cannot determine NAS CPU architecture.'
case "$arch" in
  aarch64|arm64) ;;
  *) fail "Requires 64-bit ARM fnOS; detected architecture: $arch." ;;
esac
libc=$(getconf GNU_LIBC_VERSION 2>/dev/null) || fail 'Cannot determine NAS glibc version.'
current=${libc##* }
minimum='@GLIBC_MIN@'
[[ "$current" =~ ^[0-9]+\.[0-9]+$ ]] || fail "Unexpected NAS glibc version: $libc."
IFS=. read -r current_major current_minor <<< "$current"
IFS=. read -r minimum_major minimum_minor <<< "$minimum"
if (( current_major < minimum_major || (current_major == minimum_major && current_minor < minimum_minor) )); then
  fail "This ARM64 test build requires glibc >= $minimum; NAS glibc is $current. A compatible runtime build is required."
fi
exit 0
