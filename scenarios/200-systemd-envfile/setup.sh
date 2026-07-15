#!/bin/bash
set -e
useradd -r -s /usr/sbin/nologin acme 2>/dev/null || true
mkdir -p /etc/acme
# The unit references /etc/acme/web.env which does NOT exist (the config move lost it).
rm -f /etc/acme/web.env
systemctl daemon-reload
systemctl enable acme-web >/dev/null 2>&1 || true
systemctl start acme-web >/dev/null 2>&1 || true   # will fail: missing env file
echo "setup: acme-web broken (missing EnvironmentFile)"
