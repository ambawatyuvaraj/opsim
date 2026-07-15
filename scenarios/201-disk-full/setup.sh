#!/bin/bash
set -e
mkdir -p /var/log/acme
# a real, large file (real bytes on the real overlay fs)
head -c 220m /dev/zero > /var/log/acme/debug.log 2>/dev/null || dd if=/dev/zero of=/var/log/acme/debug.log bs=1M count=220 2>/dev/null
rm -f /etc/logrotate.d/acme
echo "setup: /var/log/acme/debug.log is huge, no rotation"
