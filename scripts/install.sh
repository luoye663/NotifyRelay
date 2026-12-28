#!/bin/sh
set -eu

REPOSITORY="luoye663/NotifyRelay"
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) printf '%s\n' "error: supported architectures are amd64 and arm64" >&2; exit 1 ;;
esac
ARCHIVE="notifyrelay_linux_$arch.tar.gz"
INSTALL_DIR="/usr/local/bin"
CONFIG_DIR="/etc/notifyrelay"
DATA_DIR="/var/lib/notifyrelay"
UNIT_PATH="/etc/systemd/system/notifyrelay.service"
VERSION="latest"

usage() {
  printf '%s\n' "Usage: install.sh [--version vX.Y.Z]"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || { usage >&2; exit 2; }
      VERSION="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      exit 2
      ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  printf '%s\n' "error: run this installer as root" >&2
  exit 1
fi
if [ "$(uname -s)" != "Linux" ]; then
  printf '%s\n' "error: the binary installer supports Linux only" >&2
  exit 1
fi
if [ "$VERSION" != "latest" ] && ! printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'; then
  printf '%s\n' "error: version must use vX.Y.Z format" >&2
  exit 2
fi
for command in awk curl dd getent grep groupadd install mv sha256sum tar systemctl useradd; do
  command -v "$command" >/dev/null 2>&1 || {
    printf '%s\n' "error: required command not found: $command" >&2
    exit 1
  }
done

if [ "$VERSION" = "latest" ]; then
  RELEASE_URL="https://github.com/${REPOSITORY}/releases/latest/download"
else
  RELEASE_URL="https://github.com/${REPOSITORY}/releases/download/${VERSION}"
fi

work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT HUP INT TERM
curl --fail --location --proto '=https' --tlsv1.2 \
  --output "$work_dir/$ARCHIVE" "$RELEASE_URL/$ARCHIVE"
curl --fail --location --proto '=https' --tlsv1.2 \
  --output "$work_dir/SHA256SUMS" "$RELEASE_URL/SHA256SUMS"
(
  cd "$work_dir"
  expected="$(awk -v file="$ARCHIVE" '$2 == file || $2 == "*" file { print; exit }' SHA256SUMS)"
  [ -n "$expected" ] || { printf '%s\n' "error: archive checksum is missing" >&2; exit 1; }
  printf '%s\n' "$expected" | sha256sum --check --strict -
  tar -xzf "$ARCHIVE"
  [ -f notifyd ] || { printf '%s\n' "error: release archive does not contain notifyd" >&2; exit 1; }
  [ -f notifyrelay.service ] || { printf '%s\n' "error: release archive does not contain the systemd unit" >&2; exit 1; }
)

if ! getent group notifyrelay >/dev/null 2>&1; then
  groupadd --system notifyrelay
fi
if ! getent passwd notifyrelay >/dev/null 2>&1; then
  nologin_shell="$(command -v nologin || true)"
  [ -n "$nologin_shell" ] || nologin_shell=/bin/false
  useradd --system --gid notifyrelay --home-dir "$DATA_DIR" --shell "$nologin_shell" notifyrelay
fi
install -d -m 0750 -o root -g notifyrelay "$CONFIG_DIR"
install -d -m 0700 -o notifyrelay -g notifyrelay "$DATA_DIR"

if [ ! -f "$CONFIG_DIR/notifyrelay.env" ]; then
  command -v base64 >/dev/null 2>&1 || { printf '%s\n' "error: required command not found: base64" >&2; exit 1; }
  setup_token="$(dd if=/dev/urandom bs=32 count=1 2>/dev/null | base64 | tr -d '\n')"
  umask 0027
  {
    printf '%s\n' 'APP_BIND=0.0.0.0:8080'
    printf '%s\n' "APP_DATA_DIR=$DATA_DIR"
    printf '%s\n' 'APP_LOG_LEVEL=info'
    printf '%s\n' 'APP_LOG_FORMAT=json'
    printf '%s\n' 'APP_TIMEZONE=Asia/Shanghai'
    printf '%s\n' "APP_SETUP_TOKEN=$setup_token"
  } > "$CONFIG_DIR/notifyrelay.env"
  chown root:notifyrelay "$CONFIG_DIR/notifyrelay.env"
  chmod 0640 "$CONFIG_DIR/notifyrelay.env"
  printf '%s\n' "First-run setup token: $setup_token"
  printf '%s\n' "Store it securely, complete setup, then remove APP_SETUP_TOKEN from $CONFIG_DIR/notifyrelay.env."
fi

install -m 0755 "$work_dir/notifyd" "$INSTALL_DIR/notifyd.new"
mv -f "$INSTALL_DIR/notifyd.new" "$INSTALL_DIR/notifyd"
install -m 0644 "$work_dir/notifyrelay.service" "$UNIT_PATH"
if [ -f "$work_dir/notifyrelay-agent.service" ]; then
  if ! getent passwd notifyrelay-agent >/dev/null 2>&1; then
    useradd --system --user-group --home-dir /var/lib/notifyrelay-agent --shell /usr/sbin/nologin notifyrelay-agent
  fi
  install -m 0644 "$work_dir/notifyrelay-agent.service" /etc/systemd/system/notifyrelay-agent.service
  if [ ! -f "$CONFIG_DIR/agent.env" ]; then
    install -m 0600 /dev/null "$CONFIG_DIR/agent.env"
    printf '%s\n' 'AGENT_MASTER=unix:///run/notifyrelay/agent.sock' 'AGENT_JOIN_CODE=' > "$CONFIG_DIR/agent.env"
  fi
  if [ -f /var/lib/notifyrelay-agent/agent.identity ]; then
    printf '%s\n' "Agent V4 reuses V4 identities. For older agents, issue a new code in the console and update $CONFIG_DIR/agent.env. Keep push.key."
  else
    printf '%s\n' "For first use or an upgrade from an earlier protocol, issue a new Agent V4 code in the console, configure $CONFIG_DIR/agent.env, then run systemctl enable --now notifyrelay-agent."
  fi
fi
systemctl daemon-reload
systemctl enable notifyrelay.service >/dev/null
systemctl restart notifyrelay.service
if [ -f "$work_dir/notifyrelay-agent.service" ]; then
  systemctl try-restart notifyrelay-agent.service
fi
printf '%s\n' "NotifyRelay is installed and running on port 8080."
printf '%s\n' "Check status with: systemctl status notifyrelay"
