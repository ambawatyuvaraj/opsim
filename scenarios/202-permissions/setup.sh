#!/bin/bash
set -e
useradd -r -s /usr/sbin/nologin acme 2>/dev/null || true
mkdir -p /etc/acme /var/lib/acme
echo "ACME_PORT=8080" > /etc/acme/web.env
# health check writes a heartbeat into /var/lib/acme; make it root-owned & unwritable to acme
chown -R root:root /var/lib/acme
chmod 755 /var/lib/acme
# wrap the app so readiness depends on writing the data dir
cat > /opt/acme/acme-web.py <<'PY'
#!/usr/bin/env python3
import http.server, os
PORT=int(os.environ.get("ACME_PORT","8080"))
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        try:
            open("/var/lib/acme/heartbeat","w").write("ok")
            b=b"acme-web ok\n"; self.send_response(200)
        except Exception as e:
            b=("write failed: %s\n"%e).encode(); self.send_response(500)
        self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b)
    def log_message(self,*a): pass
http.server.HTTPServer(("127.0.0.1",PORT),H).serve_forever()
PY
systemctl daemon-reload
systemctl enable acme-web >/dev/null 2>&1 || true
systemctl restart acme-web >/dev/null 2>&1 || true
echo "setup: /var/lib/acme root-owned, acme user cannot write"
