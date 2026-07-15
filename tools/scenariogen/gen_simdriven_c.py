#!/usr/bin/env python3
"""Sim-driven content pass, wave C — DATA/INFRA/more-observability/more-ambiguity,
using only injectors validated in waves A/B (PatchImage, ScaleTo, FillDisk,
CPUStarve, ApplyManifest, DNSBreak)."""
import importlib.util, os as _os
spec = importlib.util.spec_from_file_location("gA",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "gen_simdriven.py"))
A = importlib.util.module_from_spec(spec); spec.loader.exec_module(A)
deploy, svc, http_probe, ready_probe, repo_probe = A.deploy, A.svc, A.http_probe, A.ready_probe, A.repo_probe
bug_body, exec_probe, timed, emit, app = A.bug_body, A.exec_probe, A.timed, A.emit, A.app
P_OPS,P_REL,P_NET,P_CAP,P_DATA,P_INFRA = A.P_OPS,A.P_REL,A.P_NET,A.P_CAP,A.P_DATA,A.P_INFRA
W_MID,W_SENIOR,W_STAFF,HOUR = A.W_MID,A.W_SENIOR,A.W_STAFF,A.HOUR

def prom_probe(id, query, op, threshold, empty_ok=False, timeout=10, retries=4):
    return {"id": id, "kind": "prom", "params": {
        "query": query, "op": op, "threshold": threshold,
        "empty_ok": empty_ok, "timeout_s": timeout, "retries": retries}}

S = []

# ---- 540 DATA: app's DB endpoint repointed to a dead host mid-shift (ApplyManifest) + recurs
pg = '''apiVersion: apps/v1
kind: Deployment
metadata: { name: ordersdb, namespace: default, labels: { app: ordersdb } }
spec:
  replicas: 1
  selector: { matchLabels: { app: ordersdb } }
  template:
    metadata: { labels: { app: ordersdb } }
    spec:
      containers:
        - name: postgres
          image: postgres:16-alpine
          env:
            - { name: POSTGRES_PASSWORD, value: "acme-db-local" }
            - { name: POSTGRES_DB, value: "orders" }
          ports: [{ containerPort: 5432 }]
          readinessProbe: { exec: { command: ["pg_isready","-U","postgres"] }, initialDelaySeconds: 3, periodSeconds: 3 }
          resources: { requests: { cpu: "50m", memory: "96Mi" }, limits: { cpu: "500m", memory: "384Mi" } }
---
apiVersion: v1
kind: Service
metadata: { name: ordersdb, namespace: default }
spec: { selector: { app: ordersdb }, ports: [{ port: 5432, targetPort: 5432 }] }
'''
orders_good_conf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: orders-api-conf, namespace: default }
data:
  DB_HOST: "ordersdb.default.svc.cluster.local"
'''
orders_bad_conf = orders_good_conf.replace("ordersdb.default.svc.cluster.local","ordersdb-old.dc1.acme.corp")
orders_api = deploy("orders-api", command='          command: ["/bin/sh","-c"]\n          args:\n            - |\n              H=$(cat /conf/DB_HOST)\n              until pg_isready -h "$H" -U postgres >/dev/null 2>&1; do echo "db unreachable: $H" >&2; sleep 3; done 2>/dev/null &\n              exec nginx -g \'daemon off;\'\n',
                    image="postgres:16-alpine", mounts='          volumeMounts: [{ name: conf, mountPath: /conf, readOnly: true }]\n',
                    volumes='      volumes:\n        - name: conf\n          configMap: { name: orders-api-conf }\n', probes=False)
# simpler: orders-api is nginx; readiness = a probe checks it can reach the db host from the probe pod. Use exec probe.
orders_api = deploy("orders-api", mounts='          volumeMounts: [{ name: conf, mountPath: /conf, readOnly: true }]\n',
                    volumes='      volumes:\n        - name: conf\n          configMap: { name: orders-api-conf }\n')
S.append(dict(sid="540-timed-db-endpoint", title="Orders API can't reach its database after a mid-shift config change",
  level="senior", minutes=35, project=P_DATA, issue_type="Incident", key="DATA-7050", prio="P1",
  labels=["postgres","configuration","sim-clock","dns"],
  ticket_title="Orders API DB endpoint repointed to a dead host mid-shift — connections failing",
  summary="A config change swaps the DB host to a decommissioned name on the clock. Restore the real endpoint and codify.",
  body=bug_body(
    "Orders API DB connectivity broke mid-shift. The database (ordersdb) is healthy; the API's DB_HOST config was changed to an old datacenter name that no longer resolves.",
    "Acme Retail primary cluster, namespace default; orders-api → ordersdb.",
    ["From the probe pod: getent hosts the value in the orders-api config (DB_HOST) — the current one doesn't resolve.",
     "kubectl get cm orders-api-conf -o yaml — what host is it pointing at NOW vs the real service?",
     "Restore the in-cluster service name and codify."],
    "the DB_HOST points at the real ordersdb service (resolves), and the config is codified in the repo.",
    "Restore DB_HOST to the in-cluster service and commit it."),
  tags=["postgres","sim-clock"], repo="orders-api", seed=7540, recur=int(0.15*HOUR),
  controllers=[timed("ApplyManifest", 0.03, {"manifest": orders_bad_conf, "revert_manifest": orders_good_conf})],
  broken={"manifests/00-db.yaml": pg, "manifests/05-conf.yaml": orders_good_conf,
          "manifests/10-api.yaml": orders_api + "---\n" + svc("orders-api")},
  repo_files={"k8s/conf.yaml": orders_good_conf, "k8s/api.yaml": orders_api + "---\n" + svc("orders-api"),
              "README.md":"# orders-api\nDB_HOST must be the in-cluster ordersdb service.\n"},
  solution={"00-conf-fixed.yaml": orders_good_conf},
  repo_fix={"k8s/conf.yaml": orders_good_conf.replace("ordersdb.default.svc.cluster.local","ordersdb.default.svc.cluster.local  # DB_HOST pinned DATA-7050")},
  probes=[{"id":"orders-db-resolves","kind":"dns","params":{"host":"ordersdb.default.svc.cluster.local","timeout_s":6,"retries":3}},
          {"id":"orders-conf-correct","kind":"exec","params":{"target":"jump","command":"kubectl get cm orders-api-conf -n default -o jsonpath='{.data.DB_HOST}' | grep -q '^ordersdb.default.svc.cluster.local$'","expect_status":0,"timeout_s":10,"retries":3}},
          repo_probe("orders-api","k8s/conf.yaml", r'pinned DATA-7050', id="orders-api-fix-in-repo")],
  sym=["orders-conf-correct"], root=["orders-api-fix-in-repo"], weights=W_SENIOR,
  hints=["getent the DB_HOST value from a pod — it doesn't resolve.",
         "The ConfigMap points at a decommissioned host; restore the in-cluster service name.",
         "Commit the corrected DB_HOST so a reconcile can't repoint it."]))

# ---- 512 CAP: memory pressure creeps (FillDisk analog for mem is hard; use CPUStarve-style via prom on real cAdvisor mem is set by a python allocator that grows) ----
# Reuse the disk approach but for a memory hog we deploy a small python allocator whose footprint a TimedFault bumps via ApplyManifest (raise WARM_MB) -> cAdvisor mem climbs -> prom-gated.
memcm = '''apiVersion: v1
kind: ConfigMap
metadata: { name: reindex-app, namespace: default }
data:
  app.py: |
    import http.server, os
    MB = int(os.environ.get("WARM_MB","32"))
    WARM = bytearray(MB*1024*1024)
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            b=b"reindex ok\\n"; self.send_response(200); self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b)
        def log_message(self,*a): pass
    http.server.HTTPServer(("",8080),H).serve_forever()
'''
mem_good = deploy("reindex", image="python:3.12-alpine", port=8080, replicas=1,
  command='          command: ["python","/app/app.py"]\n',
  env='          env:\n            - { name: WARM_MB, value: "32" }\n',
  mounts='          volumeMounts: [{ name: app, mountPath: /app }]\n',
  volumes='      volumes:\n        - name: app\n          configMap: { name: reindex-app }\n',
  resources='            requests: { cpu: "50m", memory: "64Mi" }\n            limits: { cpu: "500m", memory: "384Mi" }').replace('initialDelaySeconds: 2','initialDelaySeconds: 6')
mem_bad = mem_good.replace('value: "32"','value: "240"')
S.append(dict(sid="512-timed-mem-obs", title="Reindex memory climbs after a mid-shift config bump",
  level="senior", minutes=35, project=P_CAP, issue_type="Incident", key="CAP-7024", prio="P1",
  labels=["memory","observability","sim-clock","prometheus"], obs=True,
  ticket_title="Reindex working-set climbing since a mid-shift change — PromQL to identify + right-size",
  summary="A config bump inflates the memory footprint on the clock. Confirm in Prometheus, right-size it back, codify.",
  body=bug_body(
    "Reindex memory alerting fired mid-shift. A config change bumped its warm-buffer size; the working set climbed. Confirm from Prometheus and right-size it.",
    "Acme Retail primary cluster, namespace default; Prometheus scrapes cAdvisor.",
    ["PromQL: container_memory_working_set_bytes{pod=~\"reindex.*\"} — it climbed after the change.",
     "kubectl get deploy reindex -o yaml — the WARM_MB config that inflated.",
     "Restore the documented footprint and confirm the metric falls; codify."],
    "reindex working-set back under the threshold (verified in Prometheus); config codified.",
    "Right-size WARM_MB in the repo, roll out, confirm the metric drops."),
  tags=["memory","observability","sim-clock"], repo="reindex", seed=7512,
  controllers=[timed("ApplyManifest", 0.03, {"manifest": mem_bad + "---\n" + svc("reindex", target=8080), "revert_manifest": mem_good + "---\n" + svc("reindex", target=8080)})],
  broken={"manifests/00-app.yaml": memcm, "manifests/10-deploy.yaml": mem_good + "---\n" + svc("reindex", target=8080)},
  repo_files={"k8s/deploy.yaml": mem_good + "---\n" + svc("reindex", target=8080), "README.md":"# reindex\nSteady-state WARM_MB ~32.\n"},
  solution={"00-fixed.yaml": mem_good + "---\n" + svc("reindex", target=8080)},
  repo_fix={"k8s/deploy.yaml": mem_good.replace('value: "32"','value: "32"  # right-sized CAP-7024') + "---\n" + svc("reindex", target=8080)},
  probes=[prom_probe("reindex-mem-ok",'max(container_memory_working_set_bytes{namespace="default",pod=~"reindex.*",container!=""}) / 1024 / 1024', "<", 160),
          ready_probe("reindex"),
          repo_probe("reindex","k8s/deploy.yaml", r'right-sized CAP-7024')],
  sym=["reindex-mem-ok"], root=["reindex-fix-in-repo"], weights=W_SENIOR,
  hints=["PromQL container_memory_working_set_bytes on reindex — it climbed after the change.",
         "The WARM_MB config was inflated; restore the documented size.",
         "Roll out and watch the metric fall; commit the right-sized config."]))

# ---- 551 multi-fault: two DIFFERENT fault types land (image + dependency) + red herring ----
front551conf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: portal2-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://accounts.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
portal2 = deploy("portal2", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                 volumes='      volumes:\n        - name: conf\n          configMap: { name: portal2-nginx }\n').replace('httpGet: { path: "/", port: 80 }','httpGet: { path: "/healthz", port: 80 }')
accounts = deploy("accounts") + "---\n" + svc("accounts")
notifier_decoy = deploy("notifier").replace("labels: { app: notifier }\n    spec:","labels: { app: notifier }\n      annotations: { \"kubectl.kubernetes.io/restartedAt\": \"today\" }\n    spec:") + "---\n" + svc("notifier")
S.append(dict(sid="551-multi-fault-mixed", title="Portal2 erroring — two unrelated things broke at once",
  level="staff", minutes=50, project=P_OPS, issue_type="Incident", key="OPS-7060", prio="P1",
  labels=["triage","multi-fault","red-herring","sim-clock","production-issue"],
  ticket_title="Portal2 partial outage — a dependency AND its own image broke together; cause unclear",
  summary="Two DIFFERENT faults (a bad self-image and a downed dependency) land together while a restarted service distracts. Fix both; ignore the decoy.",
  body=bug_body(
    "Portal2 error rate climbed and it's messy: portal2's OWN pods look unhealthy AND the accounts dependency it calls is down. A notifier restart is on the recent-activity list too. Two real faults, one decoy.",
    "Acme Retail primary cluster, namespace default; portal2 → accounts; notifier nearby.",
    ["kubectl get pods -l app=portal2 — is portal2 itself healthy? (Its image went bad.)",
     "curl portal2 — even fixing portal2, the accounts dependency is also down. Both must be fixed.",
     "Verify the recently-restarted notifier is genuinely fine before spending time on it.",
     "Fix BOTH real faults; leave the decoy."],
    "portal2 on its known-good image AND accounts restored to baseline; portal2 serves 200 end to end; the decoy confirmed healthy and untouched.",
    "Roll portal2's image back AND restore accounts; ignore notifier."),
  tags=["triage","multi-fault","red-herring","consequence","sim-clock"], repo="portal2", seed=7551,
  # One primary fault (bad image, controller) that CAUSES a second via an explicit
  # consequence edge (the dependency drops). Both fire at the same early sim-time
  # so they co-arrive (before the incident rate slows the clock). This exercises
  # the static consequence graph, not just runtime recurrence.
  controllers=[timed("PatchImage", 0.02, {"namespace":"default","deployment":"portal2","container":"portal2","image":"acme/portal:bad","restore_image":"nginx:1.27-alpine"})],
  consequences=[{"cause_kind":"fault","cause_ref":"portal2-image-bad","effect_kind":"trigger_fault","effect_ref":"ScaleTo",
                 "fires_at_sim": int(0.02*HOUR),
                 "condition":{"namespace":"default","deployment":"accounts","replicas":0,"restore_replicas":2}}],
  broken={"manifests/00-conf.yaml": front551conf, "manifests/05-accounts.yaml": accounts,
          "manifests/06-notifier.yaml": notifier_decoy, "manifests/10-portal2.yaml": portal2 + "---\n" + svc("portal2")},
  repo_files={"k8s/portal2.yaml": portal2 + "---\n" + svc("portal2"), "k8s/accounts.yaml": accounts,
              "README.md":"# portal2\nEdge → accounts (baseline >=2). notifier is unrelated.\n"},
  solution={"00-fix.sh":"#!/bin/sh\nkubectl -n default set image deploy/portal2 portal2=nginx:1.27-alpine\nkubectl -n default scale deploy/accounts --replicas=2\nkubectl -n default rollout status deploy/portal2 --timeout=120s\nkubectl -n default rollout status deploy/accounts --timeout=120s\n"},
  repo_fix={"k8s/portal2.yaml": portal2.replace("image: nginx:1.27-alpine","image: nginx:1.27-alpine  # pinned OPS-7060") + "---\n" + svc("portal2")},
  probes=[http_probe("portal2", timeout=6),
          ready_probe("portal2", id="portal2-ready"),
          ready_probe("accounts", id="accounts-ready", assert_expr="status.readyReplicas >= 2"),
          ready_probe("notifier", id="notifier-healthy"),
          repo_probe("portal2","k8s/portal2.yaml", r'pinned OPS-7060', id="portal2-fix-in-repo")],
  sym=["portal2-http-200","portal2-ready","accounts-ready"], root=["portal2-fix-in-repo"], weights=W_STAFF,
  expert="Two DIFFERENT faults landed together: portal2's own image went bad AND its dependency was scaled down. Fix BOTH. A restarted notifier is a decoy — 'changed' is not 'broke'. Pin the image so the fix is durable.",
  hints=["Is portal2 ITSELF healthy? Its image went bad. AND what it calls is also down.",
         "Two real faults — fix both; verify the recently-restarted notifier is fine and leave it.",
         "Pin portal2's image in the repo."]))

if __name__ == "__main__":
    for sc in S:
        emit(sc)
    print("sim-driven wave C:", len(S))
