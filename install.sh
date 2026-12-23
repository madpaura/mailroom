#!/bin/sh
# Installs or updates Mailroom for the current user and keeps it running.
set -eu
[ "$(id -u)" != 0 ] || { echo "Run this as your normal user, not root."; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
bin="$HOME/.local/bin/mailroom"; unit="$HOME/.config/systemd/user/mailroom.service"
[ -f "$here/mailroom" ] || { echo "The mailroom program is not next to this script."; exit 1; }
systemctl --user stop mailroom 2>/dev/null || true
mkdir -p "$HOME/.local/bin" "$HOME/.config/systemd/user"
install -m 755 "$here/mailroom" "$bin"
if [ ! -f "$unit" ]; then
  printf 'Open Mailroom from other computers too, such as your Windows PC? [Y/n] '; read -r a
  case "$a" in
    [nN]*) opts="-listen 127.0.0.1:8420" ;;
    *) opts="-listen 0.0.0.0:8420 -tls"; "$bin" passwd ;;
  esac
  cat > "$unit" <<U
[Unit]
Description=Mailroom
After=network-online.target

[Service]
ExecStart=%h/.local/bin/mailroom $opts
Restart=on-failure
RestartSec=5
UMask=0077

[Install]
WantedBy=default.target
U
fi
systemctl --user daemon-reload
systemctl --user enable mailroom >/dev/null 2>&1
systemctl --user restart mailroom
loginctl enable-linger "$(id -un)" 2>/dev/null || echo "Note: Mailroom will only run while you are signed in."
sleep 2
if ! systemctl --user is-active --quiet mailroom; then journalctl --user -u mailroom -n 10 --no-pager; exit 1; fi
if grep -q -- '-tls' "$unit"; then
  echo "Mailroom is running. Open one of these:"
  echo "  https://localhost:8420"
  for ip in $(hostname -I 2>/dev/null); do case "$ip" in *:*|172.1[7-9].*|127.*) ;; *) echo "  https://$ip:8420" ;; esac; done
  echo "Your browser warns once about the certificate, because this computer made it itself."
else
  echo "Mailroom is running. Open http://localhost:8420"
fi
