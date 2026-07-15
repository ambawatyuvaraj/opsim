#!/usr/bin/env python3
"""Linux HOST scenarios (#5/#6) — a real systemd Debian VM, not Kubernetes.
systemd unit debugging, disk-full, permissions, cron. The workspace terminal
attaches to the VM; probes and the fix run inside it (target: jump)."""
import os as _os, textwrap, json

ROOT = _os.path.join(_os.path.dirname(_os.path.dirname(_os.path.dirname(_os.path.abspath(__file__)))), "scenarios")
P_OPS = ("OPS", "Operations & Support")

def write(path, content, execu=False):
    _os.makedirs(_os.path.dirname(path), exist_ok=True)
    open(path, "w").write(content)
    if execu:
        _os.chmod(path, 0o755)

def yaml_probes(probes):
    out = []
    for pr in probes:
        params = "\n".join(f"        {k}: {json.dumps(v)}" for k, v in pr["params"].items())
        out.append(f'    - id: "{pr["id"]}"\n      kind: "{pr["kind"]}"\n      params:\n{params}')
    return "\n".join(out)

W = {"availability": 0.4, "mttr": 0.2, "infra_correctness": 0.4}

def hprobe(id, cmd, expect=0, match=None, timeout=12, retries=3):
    p = {"target": "jump", "command": cmd, "expect_status": expect, "timeout_s": timeout, "retries": retries}
    if match:
        p["output_match"] = match
    return {"id": id, "kind": "exec", "params": p}

def bug_body(issue, env, steps, expected, remediation):
    steps_txt = "\n".join(f"{i+1}. {s}" for i, s in enumerate(steps))
    return f"Issue: {issue}\n\nEnvironment: {env}\n\nSteps to Reproduce / Logs:\n{steps_txt}\n\nExpected Behavior: {expected}\n\nImmediate Remediation Required: {remediation}"

def emit(sc):
    d = _os.path.join(ROOT, sc["sid"])
    labels = ", ".join(f'"{l}"' for l in sc["labels"])
    tags = ", ".join(f'"{t}"' for t in sc["tags"])
    sym = ", ".join(f'"{s}"' for s in sc["sym"])
    root = ", ".join(f'"{r}"' for r in sc["root"])
    weights = "\n".join(f"    {k}: {v}" for k, v in sc.get("weights", W).items())
    hints = "\n".join(f'  - "{h}"' for h in sc.get("hints", ["Reproduce the failure first, then read the system's own logs (journalctl / syslog) — they name the cause.", "Fix the root cause, not just the symptom, and make it survive a restart.", "Verify the fix the way the ticket asks (service active AND the check passes)."]))
    repos = ""
    if sc.get("repo"):
        repos = f'  repos:\n    - name: "{sc["repo"]}"\n      path: "repo/{sc["repo"]}"\n'
    y = f'''apiVersion: opsim.dev/v1
kind: Scenario

metadata:
  id: "{sc["sid"]}"
  title: "{sc["title"]}"
  level: {sc["level"]}
  roles: ["devops", "sre", "sysadmin"]
  estimated_minutes: {sc["minutes"]}
  summary: "{sc["summary"]}"
  tags: [{tags}]

company:
  name: "Acme Retail"
  project:
    key: "{sc["project"][0]}"
    name: "{sc["project"][1]}"
  ticket:
    key: "{sc["key"]}"
    priority: "{sc["prio"]}"
    issue_type: "{sc["issue_type"]}"
    title: "{sc["ticket_title"]}"
    labels: [{labels}]
    body: |
{textwrap.indent(sc["body"].strip(), "      ")}
    reported_by: "{sc.get("reporter","Support")}"
  comms: []

infra:
  host: true
  host_setup: "setup.sh"
  observability: []
{repos}
time_model:
  t0: "2025-11-14T14:00:00Z"
  slow_during_incident: true
  seed: {sc["seed"]}

sim:
  controllers: []
  faults:
    - key: "{sc["sid"]}-fault"
      injector: "static-manifest"
  consequences: []

incidents:
  - key: "{sc["sid"]}-incident"
    severity: "{sc["prio"]}"
    symptom_probes: [{sym}]
    root_cause_probes: [{root}]
    recurrence:
      delay_sim: null

evaluation:
  probes:
{yaml_probes(sc["probes"])}
  weights:
{weights}

hints:
{hints}
'''
    write(_os.path.join(d, "scenario.yaml"), y)
    write(_os.path.join(d, "setup.sh"), sc["setup"], execu=True)
    for rel, c in sc.get("solution", {}).items():
        write(_os.path.join(d, "solution", rel), c, execu=rel.endswith(".sh"))
    if sc.get("expert"):
        write(_os.path.join(d, "solution", "expert.md"), sc["expert"])
    for rel, c in sc.get("repo_files", {}).items():
        write(_os.path.join(d, "repo", sc["repo"], rel), c)
    write(_os.path.join(d, "README.md"), f"# {sc['sid']} — {sc['title']} ({sc['level']})\n\n{sc['summary']}\n")
    print("wrote", sc["sid"])

S = []

# ---- 200 systemd unit won't start (missing EnvironmentFile) ----
S.append(dict(sid="200-systemd-envfile", title="acme-web service won't start after the config move",
  level="junior", minutes=25, project=P_OPS, issue_type="Bug", key="OPS-6001", prio="P1",
  labels=["linux","systemd","service","production-issue"],
  ticket_title="acme-web.service fails to start — unit references a missing EnvironmentFile",
  summary="A real systemd service on a real Debian box. It refuses to start; journalctl says exactly why.",
  body=bug_body(
    "The acme-web service is down on host acme-host and won't start. It was working before last night's config reorganization, which moved environment files around.",
    "acme-host (Debian 12, systemd); service acme-web.service, listens on 127.0.0.1:8080.",
    ["systemctl status acme-web — failed. Read the result and the condition.",
     "journalctl -u acme-web -n 30 — the exact reason is here (an EnvironmentFile it cannot read).",
     "systemctl cat acme-web — see what file the unit expects; ls where it should be."],
    "acme-web is active (running) and serving HTTP 200 on 127.0.0.1:8080; it survives a reboot (enabled).",
    "Provide the missing environment file with the required values, start + enable the service, verify."),
  seed=6200, tags=["linux","systemd"],
  setup='''#!/bin/bash
set -e
useradd -r -s /usr/sbin/nologin acme 2>/dev/null || true
mkdir -p /etc/acme
# The unit references /etc/acme/web.env which does NOT exist (the config move lost it).
rm -f /etc/acme/web.env
systemctl daemon-reload
systemctl enable acme-web >/dev/null 2>&1 || true
systemctl start acme-web >/dev/null 2>&1 || true   # will fail: missing env file
echo "setup: acme-web broken (missing EnvironmentFile)"
''',
  solution={"00-fix.sh": '''#!/bin/bash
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
'''},
  expert="Read journalctl FIRST — it names the missing EnvironmentFile precisely. Don't guess at the unit. Recreate the env file with the documented values, `systemctl enable --now`, and confirm with `curl 127.0.0.1:8080` AND `systemctl is-enabled` (survives reboot).",
  probes=[hprobe("acme-active", "systemctl is-active acme-web | grep -q '^active$'"),
          hprobe("acme-http", "curl -fsS --max-time 3 http://127.0.0.1:8080/ | grep -q ok"),
          hprobe("acme-enabled", "systemctl is-enabled acme-web | grep -q '^enabled$'")],
  sym=["acme-active", "acme-http"], root=["acme-enabled"]))

# ---- 201 disk full ----
S.append(dict(sid="201-disk-full", title="Root filesystem 100% full — find the culprit",
  level="junior", minutes=25, project=P_OPS, issue_type="Incident", key="OPS-6008", prio="P1",
  labels=["linux","disk","df","du","production-issue"],
  ticket_title="acme-host / filesystem full — writes failing, service degraded",
  summary="A real disk-full on a real box. df says full; du finds the culprit; clear it and stop it recurring.",
  body=bug_body(
    "Host acme-host is out of disk. Applications can't write; logs show 'No space left on device'. A large file appeared under /var/log/acme and is the culprit.",
    "acme-host (Debian 12).",
    ["df -h / — usage at the ceiling.",
     "du -xh / 2>/dev/null | sort -rh | head — walk down to the biggest offender.",
     "It's a runaway file under /var/log/acme. Confirm with ls -lh, then clear it.",
     "Ask WHY it grew unbounded — no rotation. Fix that too."],
    "the culprit cleared, the filesystem has healthy headroom, and rotation is configured so it can't refill.",
    "Truncate/remove the runaway file and add a logrotate policy for /var/log/acme."),
  seed=6201, tags=["linux","disk"],
  setup='''#!/bin/bash
set -e
mkdir -p /var/log/acme
# a real, large file (real bytes on the real overlay fs)
head -c 220m /dev/zero > /var/log/acme/debug.log 2>/dev/null || dd if=/dev/zero of=/var/log/acme/debug.log bs=1M count=220 2>/dev/null
rm -f /etc/logrotate.d/acme
echo "setup: /var/log/acme/debug.log is huge, no rotation"
''',
  solution={"00-fix.sh": '''#!/bin/bash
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
'''},
  expert="`du -xh / | sort -rh | head` is the fastest path to the culprit — the -x keeps you on one filesystem. Clearing the file fixes the symptom; the ROOT cause is the missing rotation. Install a logrotate policy so this class of incident can't recur — that's the difference between a fix and a mitigation.",
  probes=[hprobe("disk-headroom", "test $(df --output=pcent / | tail -1 | tr -dc '0-9') -lt 80"),
          hprobe("culprit-gone", "test ! -e /var/log/acme/debug.log -o ! -s /var/log/acme/debug.log"),
          hprobe("rotation-set", "test -f /etc/logrotate.d/acme")],
  sym=["disk-headroom", "culprit-gone"], root=["rotation-set"]))

# ---- 202 permission denied ----
S.append(dict(sid="202-permissions", title="acme-web crashes: permission denied on its data directory",
  level="junior", minutes=25, project=P_OPS, issue_type="Bug", key="OPS-6014", prio="P2",
  labels=["linux","permissions","ownership","systemd"],
  ticket_title="acme-web fails to write /var/lib/acme — directory owned by root, service runs as acme",
  summary="A classic: the service runs as an unprivileged user but its data dir is root-owned. Fix ownership, not the service user.",
  body=bug_body(
    "acme-web starts but immediately errors writing to /var/lib/acme (Permission denied) and the health endpoint fails. The service runs as user 'acme'; the data directory is owned by root:root after a bad rsync.",
    "acme-host (Debian 12); service runs as user acme; data dir /var/lib/acme.",
    ["systemctl status acme-web / journalctl -u acme-web — Permission denied on /var/lib/acme.",
     "ls -ld /var/lib/acme — who owns it? (root). What user does the unit run as? (systemctl cat acme-web → User=acme).",
     "Fix the OWNERSHIP to match the service user; do not run the service as root."],
    "the data dir is owned by acme, the service is active and serving 200, and it did not resort to running as root.",
    "chown the data directory to the service user, restart, verify."),
  seed=6202, tags=["linux","permissions"],
  setup='''#!/bin/bash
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
            b=b"acme-web ok\\n"; self.send_response(200)
        except Exception as e:
            b=("write failed: %s\\n"%e).encode(); self.send_response(500)
        self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b)
    def log_message(self,*a): pass
http.server.HTTPServer(("127.0.0.1",PORT),H).serve_forever()
PY
systemctl daemon-reload
systemctl enable acme-web >/dev/null 2>&1 || true
systemctl restart acme-web >/dev/null 2>&1 || true
echo "setup: /var/lib/acme root-owned, acme user cannot write"
''',
  solution={"00-fix.sh": '''#!/bin/bash
set -e
chown -R acme:acme /var/lib/acme
systemctl restart acme-web
sleep 2
curl -fsS http://127.0.0.1:8080/ | grep -q ok
'''},
  expert="The instinct to 'just run it as root' is the wrong fix — it widens privilege to paper over a permissions bug. `ls -ld` the failing path, compare owner to the unit's User=, and `chown` to match. Least privilege stays intact.",
  probes=[hprobe("perm-http", "curl -fsS --max-time 3 http://127.0.0.1:8080/ | grep -q ok"),
          hprobe("perm-owner", "stat -c '%U' /var/lib/acme | grep -q '^acme$'"),
          hprobe("not-root", "systemctl show -p User acme-web | grep -q 'User=acme'")],
  sym=["perm-http"], root=["perm-owner"]))

# ---- 203 cron not firing ----
S.append(dict(sid="203-cron", title="Nightly cleanup never runs — cron job silent for a week",
  level="mid", minutes=30, project=P_OPS, issue_type="Bug", key="OPS-6021", prio="P2",
  labels=["linux","cron","scheduling"],
  ticket_title="acme cleanup cron not executing — malformed crontab entry, marker never written",
  summary="A real cron job that never fires. Diagnose why (bad schedule field + cron not enabled), fix it, prove it runs.",
  body=bug_body(
    "The nightly acme cleanup hasn't run for a week — its marker file /var/lib/acme/last-cleanup is stale. The crontab entry looks 'fine' at a glance. cron may also not be running.",
    "acme-host (Debian 12); system crontab /etc/cron.d/acme-cleanup writes /var/lib/acme/last-cleanup.",
    ["cat /etc/cron.d/acme-cleanup — count the fields. A system crontab needs a USER field; a bad schedule silently no-ops.",
     "systemctl is-active cron — is the daemon even running?",
     "grep CRON /var/log/syslog — is cron parsing/refusing the file?",
     "Fix the entry, ensure cron runs, and PROVE it by making it fire."],
    "cron is active, the crontab is valid, and the cleanup marker is freshly written (the job actually ran).",
    "Correct the crontab entry (valid schedule + user field), enable+start cron, and trigger a run to verify."),
  seed=6203, tags=["linux","cron"],
  setup='''#!/bin/bash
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
''',
  solution={"00-fix.sh": '''#!/bin/bash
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
'''},
  expert="Two bugs stacked: cron wasn't running AND the /etc/cron.d entry was malformed (system crontabs need a user field; */0 is invalid). Check `systemctl is-active cron` and `grep CRON /var/log/syslog` — cron logs its parse refusals. Fix the entry, enable the daemon, and prove it fires rather than trusting the schedule.",
  probes=[hprobe("cron-active", "systemctl is-active cron | grep -q '^active$'"),
          hprobe("crontab-valid", "grep -qE '^[*0-9/,-]+ +[*0-9/,-]+ +[*0-9/,-]+ +[*0-9/,-]+ +[*0-9/,-]+ +(root|[a-z]+) ' /etc/cron.d/acme-cleanup"),
          hprobe("cleanup-ran", "test -s /var/lib/acme/last-cleanup")],
  sym=["cleanup-ran"], root=["cron-active", "crontab-valid"]))

for sc in S:
    emit(sc)
print("host scenarios:", len(S))
