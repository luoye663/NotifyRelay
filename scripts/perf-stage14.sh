#!/usr/bin/env bash
set -euo pipefail

scenario="${1:-single}"
duration="${2:-}"
case "$scenario" in
  single)
    duration="${duration:-10m}"
    batch_size=1
    route_key=load
    bootstrap_args=(--bootstrap-channel-enabled=false --bootstrap-max-pending 1000000)
    ;;
  batch)
    duration="${duration:-30m}"
    batch_size=500
    route_key=load
    bootstrap_args=(--bootstrap-channel-enabled=false --bootstrap-max-pending 1000000)
    ;;
  digest)
    duration="${duration:-30m}"
    batch_size=1
    route_key=load-digest
    bootstrap_args=(--bootstrap-channel-enabled=true)
    ;;
  soak)
    duration="${duration:-24h}"
    batch_size=1
    route_key=load
    bootstrap_args=(--bootstrap-channel-enabled=true)
    ;;
  low-limit)
    duration="${duration:-2m}"
    batch_size=1
    route_key=load
    bootstrap_args=(--bootstrap-channel-enabled=true --bootstrap-max-pending 100 --bootstrap-fake-rate .1 --bootstrap-fake-burst 1 --bootstrap-fake-concurrency 1 --acceptance=false)
    ;;
  *)
    printf 'usage: %s single|batch|digest|soak|low-limit [duration]\n' "$0" >&2
    exit 2
    ;;
esac

if [[ "$scenario" == "soak" ]]; then
  rate="${RATE:-5}"
else
  rate="${RATE:-300}"
fi
port="${PORT:-18140}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
run_dir="${RUN_DIR:-/tmp/opencode/notifyrelay-stage14-${scenario}-${stamp}}"
data_dir="$run_dir/data"
base_url="http://127.0.0.1:${port}"

mkdir -p "$data_dir"
make build
./dist/notifyd serve --bind "127.0.0.1:${port}" --data-dir "$data_dir" >"$run_dir/server.log" 2>&1 &
server_pid=$!
sampler_pid=""

cleanup() {
  if [[ -n "$sampler_pid" ]] && kill -0 "$sampler_pid" 2>/dev/null; then
    kill -TERM "$sampler_pid" 2>/dev/null || true
    wait "$sampler_pid" 2>/dev/null || true
  fi
  if kill -0 "$server_pid" 2>/dev/null; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

for _ in $(seq 1 120); do
  if curl --fail --silent --show-error "$base_url/readyz" >/dev/null 2>&1; then
    break
  fi
  if ! kill -0 "$server_pid" 2>/dev/null; then
    printf 'notifyd exited during startup; see %s/server.log\n' "$run_dir" >&2
    exit 1
  fi
  sleep .25
done
curl --fail --silent --show-error "$base_url/readyz" >/dev/null

./dist/notifybench sample --pid "$server_pid" --data-dir "$data_dir" --metrics-url "$base_url/metrics" --interval "${SAMPLE_INTERVAL:-10s}" --duration "$duration" >"$run_dir/resources.jsonl" &
sampler_pid=$!

printf 'scenario=%s duration=%s rate=%s batch=%s run_dir=%s\n' "$scenario" "$duration" "$rate" "$batch_size" "$run_dir"
load_status=0
./dist/notifyload --url "$base_url" --rate "$rate" --duration "$duration" --batch-size "$batch_size" --route-key "$route_key" --concurrency "${CONCURRENCY:-32}" --verify "${VERIFY:-all}" --verify-sample "${VERIFY_SAMPLE:-10000}" --json-out "$run_dir/load.json" "${bootstrap_args[@]}" || load_status=$?

wait "$sampler_pid" || true
sampler_pid=""
curl --fail --silent --show-error "$base_url/metrics" >"$run_dir/metrics-final.txt"
kill -TERM "$server_pid"
wait "$server_pid"
./dist/notifybench query --data-dir "$data_dir" >"$run_dir/counts.json"
printf 'completed scenario=%s results=%s\n' "$scenario" "$run_dir"
exit "$load_status"
