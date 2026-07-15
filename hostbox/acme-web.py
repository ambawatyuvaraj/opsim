#!/usr/bin/env python3
import http.server, os
PORT = int(os.environ.get("ACME_PORT", "8080"))
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = b"acme-web ok\n"
        self.send_response(200); self.send_header("Content-Length", str(len(body))); self.end_headers()
        self.wfile.write(body)
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", PORT), H).serve_forever()
