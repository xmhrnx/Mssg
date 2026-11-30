#!/bin/sh
# Installs the Mssg mailbox relay as a systemd service and prints the QR
# code to scan with your phone.
#
#   curl -fsSL https://github.com/xmhrnx/Mssg/releases/latest/download/install-relay.sh | sh
#   sh install-relay.sh [binary] [port]
#
# binary defaults to the mssg-relay-linux-* file next to this script that
# matches this machine, downloaded from the latest release when it isn't
# there; port defaults to the first free one from 8443.
set -eu

release=https://github.com/xmhrnx/Mssg/releases/latest/download
dir=$(cd "$(dirname "$0")" 2>/dev/null && pwd || pwd)
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported CPU: $(uname -m)"; exit 1 ;;
esac
bin=${1:-$dir/mssg-relay-linux-$arch}
if [ ! -f "$bin" ]; then
  bin=$(mktemp)
  echo "Downloading mssg-relay-linux-$arch…"
  curl -fsSL -o "$bin" "$release/mssg-relay-linux-$arch" || { echo "Download failed."; exit 1; }
fi

port=${2:-}
if [ -z "$port" ]; then
  port=8443
  while ss -ltnH "sport = :$port" | grep -q .; do port=$((port + 1)); done
elif ss -ltnH "sport = :$port" | grep -q .; then
  echo "Port $port is in use; pick another."; exit 1
fi

# The address phones will reach: the public IP this machine leaves from.
host=$(curl -4fsS --max-time 5 https://api.ipify.org 2>/dev/null || hostname -I | awk '{print $1}')

install -m 755 "$bin" /usr/local/bin/mssg-relay
cat > /etc/systemd/system/mssg-relay.service <<UNIT
[Unit]
Description=Mssg mailbox relay
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/mssg-relay -data /var/lib/mssg-relay -addr :$port -host $host
DynamicUser=yes
StateDirectory=mssg-relay
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
Restart=always

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now mssg-relay
systemctl restart mssg-relay

if command -v ufw >/dev/null && ufw status | grep -q "Status: active"; then
  ufw allow "$port/tcp" >/dev/null && echo "Opened port $port in ufw."
elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
  firewall-cmd -q --permanent --add-port="$port/tcp" && firewall-cmd -q --reload && echo "Opened port $port in firewalld."
fi

sleep 2
if ! systemctl is-active -q mssg-relay; then
  echo "The relay didn't start:"; journalctl -u mssg-relay -n 20 --no-pager; exit 1
fi
curl -kfsS --max-time 5 "https://127.0.0.1:$port/healthz" >/dev/null && echo "Relay is running on port $port."
echo "If your hosting provider has its own firewall, allow TCP port $port there too."
# Read the link with the service's own data (made on its first start).
/usr/local/bin/mssg-relay -data /var/lib/mssg-relay -addr ":$port" -host "$host" -link
