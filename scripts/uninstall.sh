#!/bin/sh
set -eu

purge=false

usage() {
  printf '%s\n' "Usage: uninstall.sh [--purge]"
  printf '%s\n' "  --purge  also permanently delete configuration, data, and the service user"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --purge) purge=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  printf '%s\n' "error: run this uninstaller as root" >&2
  exit 1
fi

if [ "$purge" = false ] && [ -t 0 ]; then
  printf '%s' "Permanently delete /etc/notifyrelay and /var/lib/notifyrelay? [y/N] "
  read -r answer
  case "$answer" in
    y|Y|yes|YES) purge=true ;;
  esac
fi

systemctl disable --now notifyrelay.service >/dev/null 2>&1 || true
rm -f /etc/systemd/system/notifyrelay.service /usr/local/bin/notifyd
systemctl daemon-reload

if [ "$purge" = true ]; then
  rm -rf /etc/notifyrelay /var/lib/notifyrelay
  if getent passwd notifyrelay >/dev/null 2>&1; then
    userdel notifyrelay
  fi
  if getent group notifyrelay >/dev/null 2>&1; then
    groupdel notifyrelay
  fi
  printf '%s\n' "NotifyRelay service, configuration, and data were permanently removed."
else
  printf '%s\n' "NotifyRelay was uninstalled. Configuration and data were preserved."
  printf '%s\n' "To remove them later, run this script again with --purge."
fi
