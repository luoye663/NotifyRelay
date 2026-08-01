#!/usr/bin/env bash
set -euo pipefail

port="${PORT:-18151}"
root="${RUN_ROOT:-/tmp/opencode/notifyrelay-stage14-kill9}"
mkdir -p "$root"
make build

wait_ready() {
  local base_url="$1"
  for _ in $(seq 1 120); do
    curl --fail --silent "$base_url/readyz" >/dev/null 2>&1 && return 0
    sleep .25
  done
  return 1
}

for phase in ${PHASES:-ingest claim send complete}; do
  run_dir="$root/$phase"
  data_dir="$run_dir/data"
  signal_file="$run_dir/fault.signal"
  base_url="http://127.0.0.1:${port}"
  mkdir -p "$data_dir"

  NOTIFYRELAY_HARNESS=1 NOTIFYRELAY_FAULT_POINT="$phase" NOTIFYRELAY_FAULT_SIGNAL_FILE="$signal_file" ./dist/notifyd serve --bind "127.0.0.1:${port}" --data-dir "$data_dir" >"$run_dir/server-before.log" 2>&1 &
  server_pid=$!
  wait_ready "$base_url"

  ./dist/notifyload --url "$base_url" --rate 30 --duration 15s --batch-size 1 --concurrency 16 --verify all --acceptance=false --bootstrap-channel-enabled=true --json-out "$run_dir/load.json" >"$run_dir/load.log" 2>&1 &
  load_pid=$!
  for _ in $(seq 1 600); do
    if [[ -s "$signal_file" ]]; then
      break
    fi
    if ! kill -0 "$server_pid" 2>/dev/null; then
      printf 'server exited before %s fault signal\n' "$phase" >&2
      exit 1
    fi
    sleep .05
  done
  if [[ ! -s "$signal_file" ]]; then
    printf 'timed out waiting for %s fault signal\n' "$phase" >&2
    exit 1
  fi
  kill -KILL "$server_pid"
  wait "$server_pid" 2>/dev/null || true

  ./dist/notifyd serve --bind "127.0.0.1:${port}" --data-dir "$data_dir" >"$run_dir/server-after.log" 2>&1 &
  server_pid=$!
  wait_ready "$base_url"
  load_status=0
  wait "$load_pid" || load_status=$?
  printf '%s\n' "$load_status" >"$run_dir/load-exit.txt"
  if [[ "$phase" == "claim" || "$phase" == "send" || "$phase" == "complete" ]]; then
    sleep 95
  else
    sleep 10
  fi
  ./dist/notifybench query --data-dir "$data_dir" >"$run_dir/counts-live.json"
  kill -TERM "$server_pid"
  wait "$server_pid"
  ./dist/notifybench query --data-dir "$data_dir" >"$run_dir/counts.json"
  printf 'completed kill9 phase=%s results=%s\n' "$phase" "$run_dir"
done
