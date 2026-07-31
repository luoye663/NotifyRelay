#!/bin/sh
set -eu

required_go="go1.26"
required_node_major="24"
required_pnpm="11.5.1"

actual_go="$(go env GOVERSION)"
actual_node_major="$(node -p 'process.versions.node.split(".")[0]')"
actual_pnpm="$(pnpm --version)"

case "$actual_go" in
  "$required_go".*) ;;
  *) echo "Go 1.26.x is required; found $actual_go" >&2; exit 1 ;;
esac

if [ "$actual_node_major" != "$required_node_major" ]; then
  echo "Node.js 24 LTS is required; found $(node --version)" >&2
  exit 1
fi

if [ "$actual_pnpm" != "$required_pnpm" ]; then
  echo "pnpm $required_pnpm is required; found $actual_pnpm" >&2
  exit 1
fi
