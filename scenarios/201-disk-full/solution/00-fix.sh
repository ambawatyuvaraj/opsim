#!/bin/bash
set -e
rm -f /var/log/acme/debug.log
cat > /etc/logrotate.d/acme <<'EOF'
/var/log/acme/*.log {
  size 10M
  rotate 3
  compress
  missingok
  copytruncate
}
EOF
echo "cleared + rotation installed"
