#!/bin/sh
# Run as root on a fresh Ubuntu 24.04 VPS to install a TecnoCoin seed node.
# It expects /usr/local/bin/tecnocoind to exist already.
set -e
test -x /usr/local/bin/tecnocoind || { echo "put tecnocoind in /usr/local/bin first"; exit 1; }
id tecnocoin >/dev/null 2>&1 || useradd -r -m -d /var/lib/tecnocoin tecnocoin
mkdir -p /var/lib/tecnocoin
chown tecnocoin: /var/lib/tecnocoin
cat > /etc/systemd/system/tecnocoind.service <<'UNIT'
[Unit]
Description=TecnoCoin seed node (test network)
After=network-online.target
Wants=network-online.target

[Service]
User=tecnocoin
Group=tecnocoin
ExecStart=/usr/local/bin/tecnocoind --data-dir /var/lib/tecnocoin --p2p-bind-ip 0.0.0.0 --p2p-bind-port 22580 --rpc-bind-ip 127.0.0.1 --rpc-bind-port 22581 --zmq-rpc-bind-port 22582 --no-igd --non-interactive --log-level 0
Restart=always
RestartSec=10
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now tecnocoind
ufw allow 22580/tcp || true
systemctl --no-pager status tecnocoind | head -20
echo "seed node installed. Open TCP 22580 in the provider firewall too."
