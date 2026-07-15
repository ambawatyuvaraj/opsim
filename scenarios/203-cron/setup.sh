#!/bin/bash
set -e
mkdir -p /var/lib/acme
# malformed system crontab: missing the user field, and an invalid minute field
cat > /etc/cron.d/acme-cleanup <<'EOF'
# m h dom mon dow  command   (BROKEN: no user field; '*/0' invalid)
*/0 * * * * echo "$(date)" > /var/lib/acme/last-cleanup
EOF
rm -f /var/lib/acme/last-cleanup
systemctl stop cron 2>/dev/null || true
systemctl disable cron 2>/dev/null || true
echo "setup: cron stopped + crontab malformed"
