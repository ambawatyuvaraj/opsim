#!/bin/bash
set -e
chown -R acme:acme /var/lib/acme
systemctl restart acme-web
sleep 2
curl -fsS http://127.0.0.1:8080/ | grep -q ok
