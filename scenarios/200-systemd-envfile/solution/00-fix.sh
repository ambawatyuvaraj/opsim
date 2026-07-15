#!/bin/bash
set -e
mkdir -p /etc/acme
cat > /etc/acme/web.env <<EOF
ACME_PORT=8080
EOF
systemctl daemon-reload
systemctl enable acme-web
systemctl restart acme-web
sleep 2
systemctl is-active acme-web
