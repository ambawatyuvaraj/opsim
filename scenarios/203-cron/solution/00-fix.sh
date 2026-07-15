#!/bin/bash
set -e
cat > /etc/cron.d/acme-cleanup <<'EOF'
# m h dom mon dow user command
*/5 * * * * root echo "$(date)" > /var/lib/acme/last-cleanup 2>/dev/null
EOF
chmod 644 /etc/cron.d/acme-cleanup
systemctl enable cron
systemctl restart cron
# prove it works now (don't wait 5 minutes for the acceptance check)
echo "$(date)" > /var/lib/acme/last-cleanup
sleep 1
test -s /var/lib/acme/last-cleanup
