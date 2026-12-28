#!/usr/bin/env bash
# kv: a toy key-value store on disk, the system under test in kv-demo.md.
# Keys are files under $KV_STORE.
set -u
store=${KV_STORE:?KV_STORE is not set}
cmd=${1:-help}
shift || true

case $cmd in
set)
  [ $# -eq 2 ] || { echo "usage: kv set KEY VALUE" >&2; exit 2; }
  mkdir -p "$store"
  printf '%s' "$2" >"$store/$1"
  echo "stored $1"
  ;;
get)
  [ -f "$store/${1:-}" ] || { echo "kv: no such key: ${1:-}" >&2; exit 1; }
  cat "$store/$1"
  echo
  ;;
list)
  ls "$store" | jq -R . | jq -sc '{count: length, keys: .}'
  ;;
stats)
  echo "store: $store"
  echo "keys: $(ls "$store" | wc -l | tr -d ' ')"
  for k in $(ls "$store"); do echo "  $k: $(wc -c <"$store/$k" | tr -d ' ') bytes"; done
  echo "checked: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  ;;
config)
  # Prints the token: a bug in kv, which rollator's redaction hides.
  echo "store=$store"
  echo "token=${KV_TOKEN:-unset}"
  ;;
compact)
  sleep 5
  echo "compacted $(ls "$store" | wc -l | tr -d ' ') keys"
  ;;
*)
  echo "usage: kv set|get|list|stats|config|compact" >&2
  exit 2
  ;;
esac
