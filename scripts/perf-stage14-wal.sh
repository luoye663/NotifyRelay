#!/usr/bin/env bash
set -euo pipefail

duration="${1:-90s}"
port="${PORT:-18149}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
run_dir="${RUN_DIR:-/tmp/opencode/notifyrelay-stage14-wal-${stamp}}"
data_dir="$run_dir/data"
base_url="http://127.0.0.1:${port}"
mkdir -p "$data_dir"
make build

./dist/notifyd serve --bind "127.0.0.1:${port}" --data-dir "$data_dir" >"$run_dir/server.log" 2>&1 &
server_pid=$!
load_pid=""
reader_pid=""
cleanup() {
  for pid in "$reader_pid" "$load_pid" "$server_pid"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
}
trap cleanup EXIT INT TERM

for _ in $(seq 1 120); do
  curl --fail --silent "$base_url/readyz" >/dev/null 2>&1 && break
  sleep .25
done
curl --fail --silent --show-error "$base_url/readyz" >/dev/null

./dist/notifyload --url "$base_url" --rate 300 --duration "$duration" --batch-size 1 --concurrency 128 --verify all --acceptance=false --bootstrap-channel-enabled=false --bootstrap-max-pending 1000000 --json-out "$run_dir/load.json" >"$run_dir/load.log" 2>&1 &
load_pid=$!
sleep 10
./dist/notifybench hold-read --data-dir "$data_dir" --duration 40s >"$run_dir/reader.log" 2>&1 &
reader_pid=$!
for _ in $(seq 1 100); do
  if [[ -s "$run_dir/reader.log" ]]; then
    break
  fi
  sleep .1
done
sleep 15
./dist/notifybench checkpoint --data-dir "$data_dir" >"$run_dir/checkpoint-held.json"
wait "$reader_pid"
reader_pid=""
./dist/notifybench checkpoint --data-dir "$data_dir" >"$run_dir/checkpoint-released.json"
wait "$load_pid"
load_pid=""
sleep 1
./dist/notifybench checkpoint --data-dir "$data_dir" >"$run_dir/checkpoint-settled.json"
kill -TERM "$server_pid"
wait "$server_pid"
./dist/notifybench query --data-dir "$data_dir" >"$run_dir/counts.json"
printf 'completed WAL scenario results=%s\n' "$run_dir"
