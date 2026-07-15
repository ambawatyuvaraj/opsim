#!/usr/bin/env python3
"""Advanced catalog — sim-driven (TimedFault + real injectors), real workloads
(JVM heap, Redis), and multi-fault + red-herring scenarios. Addresses the
depth critique: faults that LAND on the sim-clock, real software failure modes,
and ambiguity where the ticket does NOT name the subsystem."""
import importlib.util, os as _os
spec = importlib.util.spec_from_file_location("g1",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "lib.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
deploy, svc, http_probe, ready_probe, repo_probe = g.deploy, g.svc, g.http_probe, g.ready_probe, g.repo_probe
bug_body, task_body = g.bug_body, g.task_body
ROOT = g.ROOT

W_MID = {"availability": 0.3, "mttr": 0.15, "error_budget_burn": 0.1, "infra_correctness": 0.2, "automation_quality": 0.25}
W_SENIOR = {"availability": 0.25, "mttr": 0.1, "error_budget_burn": 0.15, "reliability_over_time": 0.1, "infra_correctness": 0.15, "automation_quality": 0.25}
W_STAFF = {"availability": 0.2, "mttr": 0.1, "error_budget_burn": 0.2, "reliability_over_time": 0.15, "infra_correctness": 0.1, "automation_quality": 0.25}

def write(path, content, execu=False):
    _os.makedirs(_os.path.dirname(path), exist_ok=True)
    open(path, "w").write(content)
    if execu:
        _os.chmod(path, 0o755)

def yaml_probes(probes):
    import json
    out = []
    for pr in probes:
        params = "\n".join(f"        {k}: {json.dumps(v)}" for k, v in pr["params"].items())
        out.append(f'    - id: "{pr["id"]}"\n      kind: "{pr["kind"]}"\n      params:\n{params}')
    return "\n".join(out)

def controllers_yaml(cs):
    if not cs:
        return "  controllers: []"
    import json
    out = ["  controllers:"]
    for c in cs:
        out.append(f'    - name: "{c["name"]}"')
        out.append("      params:")
        def emit(d, ind):
            for k, v in d.items():
                if isinstance(v, dict):
                    out.append(f'{ind}{k}:')
                    emit(v, ind + "  ")
                else:
                    out.append(f'{ind}{k}: {json.dumps(v)}')
        emit(c.get("params", {}), "        ")
    return "\n".join(out)

def emit(sc):
    import textwrap
    d = _os.path.join(ROOT, sc["sid"])
    labels = ", ".join(f'"{l}"' for l in sc["labels"])
    tags = ", ".join(f'"{t}"' for t in sc["tags"])
    applies = "\n".join(f'    - "{a}"' for a in sorted(sc["broken"].keys()))
    sym = ", ".join(f'"{s}"' for s in sc["sym"])
    root = ", ".join(f'"{r}"' for r in sc["root"])
    weights = "\n".join(f"    {k}: {v}" for k, v in sc["weights"].items())
    hints = "\n".join(f'  - "{h}"' for h in sc["hints"])
    faults = sc.get("faults", '    - key: "%s-fault"\n      injector: "static-manifest"' % sc["sid"])
    rec = sc.get("recurrence", "      delay_sim: null")
    obs = "[prometheus, grafana, loki]" if sc.get("obs", True) else "[]"
    y = f'''apiVersion: opsim.dev/v1
kind: Scenario

metadata:
  id: "{sc["sid"]}"
  title: "{sc["title"]}"
  level: {sc["level"]}
  roles: ["devops", "sre"]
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
  comms: {sc.get("comms","[]")}

infra:
  cluster:
    nodes: 1
    k8s_version: "v1.30"
  observability: {obs}
  images: []
  repos:
    - name: "{sc["repo"]}"
      path: "repo/{sc["repo"]}"
  apply:
{applies}

time_model:
  t0: "2025-11-14T14:00:00Z"
  slow_during_incident: true
  seed: {sc["seed"]}

sim:
{controllers_yaml(sc.get("controllers", []))}
  faults:
{faults}
  consequences: []

incidents:
  - key: "{sc["sid"]}-incident"
    severity: "{sc["prio"]}"
    symptom_probes: [{sym}]
    root_cause_probes: [{root}]
    recurrence:
{rec}

evaluation:
  slo_objective: {sc.get("slo", 0.99)}
  probes:
{yaml_probes(sc["probes"])}
  weights:
{weights}

hints:
{hints}
'''
    write(_os.path.join(d, "scenario.yaml"), y)
    for rel, c in sc["broken"].items():
        write(_os.path.join(d, rel), c)
    for rel, c in sc.get("repo_files", {}).items():
        write(_os.path.join(d, "repo", sc["repo"], rel), c)
    for rel, c in sc.get("solution", {}).items():
        write(_os.path.join(d, "solution", rel), c, execu=rel.endswith(".sh"))
    for rel, c in sc.get("repo_fix", {}).items():
        write(_os.path.join(d, "solution", "repo-fix", sc["repo"], rel), c)
    write(_os.path.join(d, "README.md"), f"# {sc['sid']} — {sc['title']} ({sc['level']})\n\n{sc['summary']}\n")
    print("wrote", sc["sid"])

def exec_probe(id, cmd, target=None, ns="default", sel=None, pod=None, expect=0, match=None, timeout=12, retries=3):
    params = {"command": cmd, "expect_status": expect, "timeout_s": timeout, "retries": retries}
    if target: params["target"] = target
    if ns: params["namespace"] = ns
    if sel: params["pod_selector"] = sel
    if pod: params["pod"] = pod
    if match: params["output_match"] = match
    return {"id": id, "kind": "exec", "params": params}

S = []
P_OPS = ("OPS", "Operations & Support"); P_NET = ("NET","Network & Traffic Engineering")
P_CAP = ("CAP","Capacity & Performance"); P_DATA = ("DATA","Data Platform")

# ============ 070 — sim-driven: dependency scaled down mid-shift (TimedFault+ScaleTo)
frontconf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: shop-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://inventory.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
front = deploy("shop", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
               volumes='      volumes:\n        - name: conf\n          configMap: { name: shop-nginx }\n').replace(
               'httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
inv = deploy("inventory")
S.append(dict(sid="070-timed-regression", title="Checkout starts erroring an hour into the shift — nothing was deployed",
  level="mid", minutes=30, project=P_OPS, issue_type="Incident", key="OPS-5510", prio="P1",
  labels=["kubernetes","dependency","autoscaler","production-issue"],
  ticket_title="Shop 502s appeared mid-shift with no deploy — dependency capacity dropped",
  summary="The page worked at the start of your shift, then broke. The fault LANDS on the clock, not at t0 — find what changed and when.",
  body=bug_body(
    "Shop pages started 502ing partway into the shift. Change management shows NO deploy in the window. Something reduced the inventory dependency's capacity on its own — an autoscaler or a stale policy.",
    "Acme Retail primary cluster, namespace default; shop → inventory.",
    ["Watch the event feed / your own `kubectl get deploy -w`: when did inventory's replicas drop?",
     "curl the shop service — 502 once the dependency is gone.",
     "kubectl get deploy inventory — 0 desired now; it wasn't at shift start."],
    "inventory restored to its baseline (2 replicas); shop serving 200; the change codified so it holds.",
    "Restore capacity, then pin the baseline in the repo so the next reconcile can't drop it."),
  tags=["kubernetes","sim-clock"], repo="shop", seed=3070,
  controllers=[{"name": "TimedFault", "params": {"injector": "ScaleTo", "at_sim_h": 0.05,
                "params": {"namespace": "default", "deployment": "inventory", "replicas": 0}}}],
  broken={"manifests/00-conf.yaml": frontconf, "manifests/05-inventory.yaml": inv + "---\n" + svc("inventory"),
          "manifests/10-shop.yaml": front + "---\n" + svc("shop")},
  repo_files={"k8s/inventory.yaml": inv + "---\n" + svc("inventory"), "k8s/shop.yaml": front + "---\n" + svc("shop"),
              "README.md": "# shop\nBaseline: inventory runs >= 2 replicas (capacity doc).\n"},
  solution={"00-restore.sh": "#!/bin/sh\nkubectl -n default scale deploy/inventory --replicas=2\nkubectl -n default rollout status deploy/inventory --timeout=120s\n"},
  repo_fix={"k8s/inventory.yaml": inv.replace("replicas: 2", "replicas: 2  # baseline pinned OPS-5510") + "---\n" + svc("inventory")},
  probes=[http_probe("shop", timeout=6),
          ready_probe("inventory", assert_expr="status.readyReplicas >= 2", id="inventory-ready"),
          repo_probe("shop", "k8s/inventory.yaml", r'baseline pinned OPS-5510', id="shop-fix-in-repo")],
  sym=["shop-http-200", "inventory-ready"], root=["shop-fix-in-repo"], weights=W_MID,
  hints=["This is not broken-at-start. WHEN did it break? The event feed and `-w` tell you.",
         "The dependency lost capacity with no deploy — replicas dropped under it.",
         "Restore now, then pin the baseline so it survives the next reconcile."]))

# ============ 071 — sim-driven disk pressure (TimedFault + FillDisk)
writer = deploy("ledger", image="alpine:3.21",
  command='          command: ["sh", "-c", "mkdir -p /data; while true; do echo tick >> /data/app.log; sleep 5; done & exec httpd -f -p 80 -h /data 2>/dev/null || (apk add --no-cache busybox-extras >/dev/null 2>&1; while true; do sleep 3600; done)"]\n',
  probes=False,
  mounts='          volumeMounts: [{ name: data, mountPath: /data }]\n',
  volumes='      volumes:\n        - name: data\n          emptyDir: {}\n')
# simpler: nginx serving, with a data emptyDir the fill lands in; symptom = fill file present
writer = deploy("ledger", replicas=1,
  mounts='          volumeMounts: [{ name: data, mountPath: /data }]\n',
  volumes='      volumes:\n        - name: data\n          emptyDir: {}\n')
S.append(dict(sid="071-disk-pressure", title="Ledger volume filling up — writes will fail soon",
  level="senior", minutes=35, project=P_OPS, issue_type="Incident", key="OPS-5517", prio="P1",
  labels=["disk","storage","log-rotation","production-issue"],
  ticket_title="Ledger data volume approaching full — a large file appeared, growing",
  summary="Disk fills on the clock (real bytes to a real volume). Find the culprit file, clear it, and stop it recurring.",
  body=bug_body(
    "Disk-usage alerting fired for the ledger service's data volume. A single large file appeared and is growing; if it hits the ceiling, writes fail and ledger stops. This started during the shift, not at deploy.",
    "Acme Retail primary cluster, namespace default; ledger /data volume.",
    ["kubectl exec into a ledger pod: `du -sh /data/*` — what is eating the space?",
     "The culprit is a real file. Confirm its size with `ls -lh`.",
     "Clear it — but ask WHY it grew (rotation? a debug dump?) so it doesn't come back."],
    "the oversized file cleared; the volume has headroom; rotation codified so it can't recur.",
    "Clear the file now, then commit a log-rotation policy to the repo (the honest fix — clearing alone recurs)."),
  tags=["disk","storage","sim-clock"], repo="ledger", seed=3071,
  controllers=[{"name": "TimedFault", "params": {"injector": "FillDisk", "at_sim_h": 0.05,
                "params": {"namespace": "default", "pod_selector": "app=ledger", "path": "/data/debug.dump", "megabytes": 96}}}],
  broken={"manifests/app.yaml": writer + "---\n" + svc("ledger")},
  repo_files={"k8s/app.yaml": writer + "---\n" + svc("ledger"),
              "README.md": "# ledger\n/data holds append-only logs. Rotation policy: see logrotate.conf (add it).\n"},
  solution={"00-clear.sh": "#!/bin/sh\nkubectl -n default rollout status deploy/ledger --timeout=120s\nkubectl -n default exec deploy/ledger -- sh -c 'rm -f /data/debug.dump'\n"},
  repo_fix={"logrotate.conf": "/data/*.log {\n  size 10M\n  rotate 3\n  compress\n  missingok\n}\n# OPS-5517: rotate app logs so /data cannot fill again\n"},
  probes=[exec_probe("ledger-disk-clear", "P=/data/debug.dump; test ! -s $P", sel="app=ledger"),
          ready_probe("ledger"),
          repo_probe("ledger", "logrotate.conf", r'OPS-5517', id="ledger-fix-in-repo")],
  sym=["ledger-disk-clear"], root=["ledger-fix-in-repo"], weights=W_SENIOR,
  hints=["`du -sh /data/*` from inside the pod names the culprit immediately.",
         "It's one big file. Clearing it fixes the symptom.",
         "Clearing alone RECURS. Commit a rotation policy — that's the root-cause credit."]))

# ============ 072 — sim-driven CPU saturation (TimedFault + CPUStarve)
cpuapp = deploy("recommender", replicas=1)
S.append(dict(sid="072-cpu-saturation", title="Recommender latency spiking — CPU pegged, no traffic change",
  level="senior", minutes=35, project=P_CAP, issue_type="Incident", key="CAP-5019", prio="P1",
  labels=["cpu","saturation","observability","production-issue"],
  ticket_title="Recommender CPU saturated mid-shift — runaway processes inside the pod",
  summary="CPU pegs on the clock — real busy processes appear in the pod. Diagnose from process state, kill them, and cap it.",
  body=bug_body(
    "Recommender p99 latency spiked and CPU is pegged at the limit. Request rate is flat (check Prometheus). Something is burning CPU INSIDE the pod that isn't request handling.",
    "Acme Retail primary cluster, namespace default; recommender.",
    ["kubectl top pod (or exec + `ps aux --sort=-%cpu | head`) — what is eating CPU?",
     "Rule out load: is request rate actually up? (It isn't — that's the point.)",
     "Find and stop the runaway processes; then ensure a limit caps the blast radius."],
    "no runaway CPU consumers; the container has a CPU limit; readiness/latency recover.",
    "Kill the runaway processes now, and confirm the container declares a CPU limit in the repo (codified guard)."),
  tags=["cpu","observability","sim-clock"], repo="recommender", seed=3072,
  controllers=[{"name": "TimedFault", "params": {"injector": "CPUStarve", "at_sim_h": 0.05,
                "params": {"namespace": "default", "pod_selector": "app=recommender", "workers": 2}}}],
  broken={"manifests/app.yaml": cpuapp + "---\n" + svc("recommender")},
  repo_files={"k8s/app.yaml": cpuapp + "---\n" + svc("recommender"),
              "README.md": "# recommender\nCPU limit MUST be set (guards against runaway loops).\n"},
  solution={"00-kill.sh": "#!/bin/sh\nkubectl -n default rollout status deploy/recommender --timeout=120s\nkubectl -n default exec deploy/recommender -- sh -c \"pkill -f '[o]psim_cpuload' 2>/dev/null; rm -f /tmp/opsim-cpu.on; true\"\n"},
  repo_fix={"k8s/app.yaml": cpuapp.replace('limits: { cpu: "200m", memory: "128Mi" }',
                                           'limits: { cpu: "200m", memory: "128Mi" }  # CPU limit enforced CAP-5019') + "---\n" + svc("recommender")},
  probes=[exec_probe("recommender-cpu-calm", "! grep -lq '[o]psim_cpuload' /proc/[0-9]*/cmdline 2>/dev/null", sel="app=recommender"),
          ready_probe("recommender"),
          repo_probe("recommender", "k8s/app.yaml", r'CPU limit enforced CAP-5019', id="recommender-fix-in-repo")],
  sym=["recommender-cpu-calm"], root=["recommender-fix-in-repo"], weights=W_SENIOR,
  hints=["`ps aux --sort=-%cpu` in the pod names the offenders.",
         "Confirm it's NOT load — request rate is flat in Prometheus.",
         "Kill them, then make sure a CPU limit is committed so it can't run away unbounded."]))

# ============ 090 — real JVM heap OOM
jvmcm = '''apiVersion: v1
kind: ConfigMap
metadata: { name: pricing-jvm-app, namespace: default }
data:
  Main.java: |
    import com.sun.net.httpserver.*;
    import java.io.*; import java.net.*; import java.util.*;
    public class Main {
      static final List<byte[]> WARM = new ArrayList<>();
      public static void main(String[] a) throws Exception {
        // pricing tables warm ~180MB of heap at boot — by design
        for (int i=0;i<180;i++) WARM.add(new byte[1024*1024]);
        HttpServer s = HttpServer.create(new InetSocketAddress(8080),0);
        s.createContext("/", ex -> { byte[] b="pricing ok\\n".getBytes(); ex.sendResponseHeaders(200,b.length); ex.getResponseBody().write(b); ex.close(); });
        s.start();
      }
    }
'''
jvm_bad = deploy("pricing-jvm", image="eclipse-temurin:21-jdk-alpine", port=8080,
  command='          command: ["sh","-c","cp /app/Main.java /tmp/ && cd /tmp && javac Main.java && exec java -Xmx96m Main"]\n',
  mounts='          volumeMounts: [{ name: app, mountPath: /app }]\n',
  volumes='      volumes:\n        - name: app\n          configMap: { name: pricing-jvm-app }\n',
  resources='            requests: { cpu: "100m", memory: "160Mi" }\n            limits: { cpu: "1", memory: "768Mi" }').replace(
  'httpGet: { path: "/", port: 8080 }','httpGet: { path: "/", port: 8080 }').replace('initialDelaySeconds: 2','initialDelaySeconds: 20').replace('periodSeconds: 3','periodSeconds: 5')
jvm_good = jvm_bad.replace("-Xmx96m", "-Xmx384m")
S.append(dict(sid="090-jvm-heap", title="Pricing (JVM) OutOfMemoryError at boot — heap too small for the warm cache",
  level="senior", minutes=35, project=P_DATA, issue_type="Bug", key="DATA-4990", prio="P1",
  labels=["jvm","heap","oom","java"],
  ticket_title="pricing-jvm crash-loops — java.lang.OutOfMemoryError: Java heap space during warm-up",
  summary="A REAL JVM: -Xmx is below the boot heap footprint. Read the stack trace, size the heap, know the difference between heap and container limit.",
  body=bug_body(
    "The pricing service (JVM) crash-loops. Logs show java.lang.OutOfMemoryError: Java heap space during startup — the pricing tables warm ~180MB of heap by design, but -Xmx is set to 96m.",
    "Acme Retail primary cluster, namespace default; pricing-jvm (Temurin 21).",
    ["kubectl logs <pod> --previous — the Java stack trace names OutOfMemoryError: Java heap space.",
     "Note: the CONTAINER memory limit is 512Mi — plenty. This is the JVM's -Xmx, a different ceiling.",
     "Size -Xmx above the warm-cache footprint, but leave headroom below the container limit for non-heap (metaspace, threads, direct buffers)."],
    "the JVM boots, warms its cache, and serves 200; -Xmx sized for the workload within the container limit.",
    "Raise -Xmx to clear the ~180MB warm-up with headroom (e.g. 384m under a 512Mi container), commit."),
  tags=["jvm","java","heap"], repo="pricing-jvm", seed=3090, obs=True,
  broken={"manifests/00-app.yaml": jvmcm, "manifests/10-deploy.yaml": jvm_bad + "---\n" + svc("pricing-jvm", target=8080)},
  repo_files={"k8s/deploy.yaml": jvm_bad + "---\n" + svc("pricing-jvm", target=8080),
              "README.md": "# pricing-jvm\nWarms ~180MB heap at boot. -Xmx must exceed that; container limit is separate.\n"},
  solution={"00-fixed.yaml": jvm_good + "---\n" + svc("pricing-jvm", target=8080)},
  repo_fix={"k8s/deploy.yaml": jvm_good + "---\n" + svc("pricing-jvm", target=8080)},
  probes=[http_probe("pricing-jvm", timeout=8), ready_probe("pricing-jvm"),
          repo_probe("pricing-jvm", "k8s/deploy.yaml", r'-Xmx384m')],
  sym=["pricing-jvm-http-200", "pricing-jvm-ready"], root=["pricing-jvm-fix-in-repo"], weights=W_SENIOR,
  hints=["Read the JVM stack trace in --previous logs: OutOfMemoryError, Java heap space.",
         "Heap (-Xmx) is NOT the container memory limit. The limit is 512Mi; -Xmx is 96m.",
         "Size -Xmx above the ~180MB warm-up, below the container limit (leave room for metaspace/threads)."]))

# ============ 091 — real Redis maxmemory + noeviction
redis_bad = deploy("cart-cache", image="redis:7-alpine", port=6379,
  command='          command: ["redis-server", "--maxmemory", "3mb", "--maxmemory-policy", "noeviction"]\n',
  probes=False,
  resources='            requests: { cpu: "25m", memory: "48Mi" }\n            limits: { cpu: "200m", memory: "128Mi" }')
redis_bad = redis_bad + '''          readinessProbe:
            tcpSocket: { port: 6379 }
            initialDelaySeconds: 2
            periodSeconds: 3
'''
redis_good = redis_bad.replace('"--maxmemory", "3mb", "--maxmemory-policy", "noeviction"',
                               '"--maxmemory", "96mb", "--maxmemory-policy", "allkeys-lru"')
S.append(dict(sid="091-redis-eviction", title="Cart writes failing — Redis OOM command not allowed",
  level="senior", minutes=35, project=P_DATA, issue_type="Incident", key="DATA-4997", prio="P1",
  labels=["redis","maxmemory","eviction","production-issue"],
  ticket_title="cart-cache rejecting writes — OOM command not allowed when used memory > maxmemory",
  summary="A REAL Redis with a 3mb ceiling and noeviction. Writes fail once full. Size it and pick an eviction policy that fits a cache.",
  body=bug_body(
    "Adding items to cart fails. cart-cache (Redis) rejects writes with: OOM command not allowed when used memory > 'maxmemory'. maxmemory is 3mb with policy noeviction — once full, every write errors.",
    "Acme Retail primary cluster, namespace default; cart-cache (redis:7).",
    ["kubectl exec into the pod: `redis-cli info memory` (maxmemory) and try `redis-cli set k v` once it's full — OOM.",
     "`redis-cli config get maxmemory-policy` — noeviction means Redis refuses writes instead of evicting.",
     "This is a CACHE: it should evict cold keys, and 3mb is far too small."],
    "writes succeed; maxmemory sized sanely; eviction policy appropriate for a cache (allkeys-lru).",
    "Raise maxmemory and set an LRU eviction policy in the repo, roll out, verify a write succeeds."),
  tags=["redis","cache"], repo="cart-cache", seed=3091,
  broken={"manifests/app.yaml": redis_bad + "---\n" + svc("cart-cache", target=6379)},
  repo_files={"k8s/app.yaml": redis_bad + "---\n" + svc("cart-cache", target=6379),
              "README.md": "# cart-cache\nRedis cache. A cache EVICTS; it does not refuse writes.\n"},
  solution={"00-fixed.yaml": redis_good + "---\n" + svc("cart-cache", target=6379)},
  repo_fix={"k8s/app.yaml": redis_good + "---\n" + svc("cart-cache", target=6379)},
  probes=[exec_probe("cart-write-ok",
            "for i in $(seq 1 200); do redis-cli set k$i vvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvv >/dev/null 2>&1; done; redis-cli set final ok 2>&1 | grep -q OK",
            sel="app=cart-cache"),
          ready_probe("cart-cache"),
          repo_probe("cart-cache", "k8s/app.yaml", r'allkeys-lru')],
  sym=["cart-write-ok"], root=["cart-cache-fix-in-repo"], weights=W_SENIOR,
  hints=["`redis-cli set` once full returns the exact OOM error — reproduce it.",
         "noeviction is the wrong policy for a CACHE. And 3mb is tiny.",
         "Raise maxmemory and switch to allkeys-lru; commit and roll out."]))

# ============ 080 — multi-fault + red herring (staff)
# storefront 502s. Looks like storefront. Actually: catalog (dependency) has a bad
# config AND payments was recently restarted (healthy red herring). Two things to
# check; the ticket names neither cause.
sf_conf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: portal-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://catalogsvc.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
sf_conf_good = sf_conf.replace("catalogsvc.default", "catalog.default")
portal = deploy("portal", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                volumes='      volumes:\n        - name: conf\n          configMap: { name: portal-nginx }\n').replace(
                'httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
catalog = deploy("catalog") + "---\n" + svc("catalog")
# red herring: payments deployment, healthy, recently "changed" (has an annotation)
payments_rh = deploy("payments").replace("labels: { app: payments }\n    spec:",
   "labels: { app: payments }\n      annotations: { \"kubectl.kubernetes.io/restartedAt\": \"today\" }\n    spec:") + "---\n" + svc("payments")
S.append(dict(sid="080-ambiguous-502", title="Error rate up across the storefront — cause unknown",
  level="staff", minutes=50, project=P_OPS, issue_type="Incident", key="OPS-5601", prio="P1",
  labels=["triage","multi-signal","red-herring","production-issue"],
  ticket_title="Storefront error rate elevated — multiple services touched recently, root cause unclear",
  summary="The ticket names no subsystem. One dependency is genuinely misconfigured; another service was recently restarted but is fine. Triage the signals, ignore the red herring, fix the real cause.",
  body=bug_body(
    "Storefront error rate is elevated. On-call is unsure what broke. Recent activity touched several services (a payments restart, a catalog config change). The alert points at the storefront edge, but the storefront itself may be innocent.",
    "Acme Retail primary cluster, namespace default; portal → catalog; payments in the same namespace.",
    ["Reproduce: curl the portal service — 502. Is portal itself healthy? (Check its pods AND what it proxies to.)",
     "Enumerate what changed: `kubectl get events`, restart annotations, config diffs. Not everything that changed is the cause.",
     "Trace the actual request path from portal. Which hop fails, and why? Verify the RED HERRING (payments) is genuinely fine before spending time on it."],
    "portal serves 200 end to end; the real misconfiguration fixed and codified; the red-herring service confirmed healthy and left alone.",
    "Find the real broken hop (not the recently-restarted one), fix it in the repo, verify end to end."),
  tags=["triage","multi-signal"], repo="portal", seed=3080,
  broken={"manifests/00-conf.yaml": sf_conf, "manifests/05-catalog.yaml": catalog,
          "manifests/06-payments.yaml": payments_rh, "manifests/10-portal.yaml": portal + "---\n" + svc("portal")},
  repo_files={"k8s/conf.yaml": sf_conf, "k8s/portal.yaml": portal + "---\n" + svc("portal"),
              "README.md": "# portal\nEdge proxy → catalog. (payments is unrelated to this path.)\n"},
  solution={"00-conf-fixed.yaml": sf_conf_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/portal\nkubectl -n default rollout status deploy/portal --timeout=120s\n"},
  repo_fix={"k8s/conf.yaml": sf_conf_good},
  probes=[http_probe("portal", timeout=6),
          ready_probe("payments", id="payments-healthy"),  # red herring stays green throughout
          repo_probe("portal", "k8s/conf.yaml", r'catalog\.default')],
  sym=["portal-http-200"], root=["portal-fix-in-repo"], weights=W_STAFF,
  hints=["Reproduce first. Is the storefront actually the broken thing, or the messenger?",
         "List what changed — then separate 'changed' from 'broke'. A restart is not a bug.",
         "Trace the request hop by hop. The failing hop names the upstream that doesn't resolve.",
         "Confirm the red herring is fine and LEAVE IT. Fix the real config, commit, restart."]))

for sc in S:
    emit(sc)
print("advanced:", len(S))

# ============ observability-required scenarios (#4): the ticket is an ALERT;
# diagnosis MUST come from PromQL/LogQL, not kubectl describe.

def prom_probe(id, query, op, threshold, empty_ok=False, timeout=10, retries=4):
    return {"id": id, "kind": "prom", "params": {
        "query": query, "op": op, "threshold": threshold,
        "empty_ok": empty_ok, "timeout_s": timeout, "retries": retries}}

def loki_probe(id, query, op, threshold, since_m=10, timeout=10, retries=4):
    return {"id": id, "kind": "loki", "params": {
        "query": query, "op": op, "threshold": threshold,
        "since_m": since_m, "timeout_s": timeout, "retries": retries}}

O = []

# 095 — memory pressure visible only in Prometheus (cAdvisor). A python app warms
# a big buffer; the alert names no pod. User must query container_memory_working_set_bytes.
memcm = '''apiVersion: v1
kind: ConfigMap
metadata: { name: analytics-app, namespace: default }
data:
  app.py: |
    import http.server, os
    MB = int(os.environ.get("WARM_MB","220"))
    WARM = bytearray(MB*1024*1024)   # warms a big buffer — visible in cAdvisor
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            b=b"analytics ok\\n"; self.send_response(200)
            self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b)
        def log_message(self,*a): pass
    http.server.HTTPServer(("",8080),H).serve_forever()
'''
mem_bad = g.deploy("analytics", image="python:3.12-alpine", port=8080, replicas=1,
  command='          command: ["python","/app/app.py"]\n',
  env='          env:\n            - { name: WARM_MB, value: "220" }\n',
  mounts='          volumeMounts: [{ name: app, mountPath: /app }]\n',
  volumes='      volumes:\n        - name: app\n          configMap: { name: analytics-app }\n',
  resources='            requests: { cpu: "50m", memory: "64Mi" }\n            limits: { cpu: "500m", memory: "384Mi" }',
  labels_extra=', prometheus.io/scrape: "false"').replace('initialDelaySeconds: 2','initialDelaySeconds: 8')
mem_good = mem_bad.replace('value: "220"','value: "48"')
O.append(dict(sid="095-obs-mem-alert", title="Alert: high container memory — service unknown",
  level="senior", minutes=35, project=P_CAP, issue_type="Incident", key="CAP-5030", prio="P1",
  labels=["observability","prometheus","promql","memory","production-issue"],
  ticket_title="ContainerMemoryHigh firing — identify the workload from Prometheus and remediate",
  summary="The ticket is an ALERT with no pod name. You must use PromQL against real cAdvisor metrics to find the culprit, then fix its footprint.",
  body=g.bug_body(
    "PagerDuty alert ContainerMemoryHigh is firing for the primary cluster. No pod is named. Use the metrics — this is a Prometheus/PromQL exercise, not a kubectl-describe one.",
    "Acme Retail primary cluster, namespace default; Prometheus scrapes cAdvisor.",
    ["Open the Dashboards tab (Grafana) or query Prometheus: topk(3, container_memory_working_set_bytes{namespace=\"default\"}) — which pod dominates?",
     "The culprit warms an oversized in-memory buffer (WARM_MB). Confirm the working set in the graph.",
     "Reduce the footprint to the documented steady-state and confirm the metric drops."],
    "the offending workload's working set is back under the alert threshold (verified in Prometheus).",
    "Right-size the buffer config in the repo, roll out, and confirm container_memory_working_set_bytes falls below the threshold."),
  tags=["observability","promql"], repo="analytics", seed=3095, obs=True,
  broken={"manifests/00-app.yaml": memcm, "manifests/10-deploy.yaml": mem_bad + "---\n" + g.svc("analytics", target=8080)},
  repo_files={"k8s/deploy.yaml": mem_bad + "---\n" + g.svc("analytics", target=8080),
              "README.md": "# analytics\nSteady-state warm buffer is ~48MB (WARM_MB). 220 is a misconfiguration.\n"},
  solution={"00-fixed.yaml": mem_good + "---\n" + g.svc("analytics", target=8080)},
  repo_fix={"k8s/deploy.yaml": mem_good + "---\n" + g.svc("analytics", target=8080)},
  probes=[prom_probe("analytics-mem-ok",
            'max(container_memory_working_set_bytes{namespace="default",pod=~"analytics.*",container!=""}) / 1024 / 1024',
            "<", 160),
          g.ready_probe("analytics"),
          g.repo_probe("analytics", "k8s/deploy.yaml", r'value: "48"')],
  sym=["analytics-mem-ok"], root=["analytics-fix-in-repo"], weights=W_SENIOR, slo=0.99,
  hints=["Don't kubectl-describe your way through 30 pods. Query Prometheus: topk on container_memory_working_set_bytes.",
         "The Dashboards tab has Grafana wired to the same Prometheus.",
         "The culprit's config warms an oversized buffer. Right-size it and watch the metric fall."]))

# 096 — error-log spike visible only in Loki (LogQL)
logcm = '''apiVersion: v1
kind: ConfigMap
metadata: { name: gateway-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      # a broken upstream makes nginx log a flood of errors (visible in Loki)
      location / { proxy_pass http://nonexistent-upstream.default.svc.cluster.local/; proxy_connect_timeout 1s; }
      location /healthz { return 200 'ok'; }
    }
'''
logcm_good = logcm.replace("nonexistent-upstream.default", "echo.default")
echo = g.deploy("echo") + "---\n" + g.svc("echo")
gwdep = g.deploy("gateway",
  mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
  volumes='      volumes:\n        - name: conf\n          configMap: { name: gateway-nginx }\n',
  labels_extra=', prometheus.io/scrape: "false"').replace('httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
O.append(dict(sid="096-obs-log-spike", title="Alert: error-log rate spiking on the gateway",
  level="senior", minutes=35, project=P_NET, issue_type="Incident", key="NET-4970", prio="P1",
  labels=["observability","loki","logql","logs","production-issue"],
  ticket_title="High error-log rate on gateway — find the cause in Loki and fix the upstream",
  summary="A LogQL exercise: the gateway floods error logs. Query Loki to see WHY (a dead upstream), then fix it. Diagnosis comes from logs, not guesswork.",
  body=g.bug_body(
    "Loki alerting shows the gateway's error-log rate spiking. Users report intermittent failures. The cause is in the logs — use LogQL, don't guess.",
    "Acme Retail primary cluster, namespace default; Loki ingests all pod logs via promtail.",
    ["Dashboards tab (Grafana Explore) or LogQL: {namespace=\"default\",pod=~\"gateway.*\"} |= \"error\" — read what nginx is complaining about.",
     "The errors name an upstream that cannot be resolved/connected. Which upstream? Does it exist?",
     "Point the gateway at the real upstream; the error-log rate should collapse."],
    "the gateway proxies to a real upstream and the error-log rate falls back to baseline (verified in Loki), with 200s end to end.",
    "Fix the upstream in the repo config, roll out, and confirm the Loki error rate drops."),
  tags=["observability","logql"], repo="gateway", seed=3096, obs=True,
  broken={"manifests/00-conf.yaml": logcm, "manifests/05-echo.yaml": echo,
          "manifests/10-gateway.yaml": gwdep + "---\n" + g.svc("gateway")},
  repo_files={"k8s/conf.yaml": logcm, "k8s/gateway.yaml": gwdep + "---\n" + g.svc("gateway"),
              "README.md": "# gateway\nProxies to the echo service. (An upstream typo floods error logs.)\n"},
  solution={"00-conf-fixed.yaml": logcm_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/gateway\nkubectl -n default rollout status deploy/gateway --timeout=120s\n"},
  repo_fix={"k8s/conf.yaml": logcm_good},
  probes=[g.http_probe("gateway", timeout=6),
          {"id": "gateway-errors-low", "kind": "loki", "params": {
            "query": '{namespace="default",pod=~"gateway.*"} |= "error"',
            "min_lines": 0, "max_lines": 3, "since_m": 1, "timeout_s": 10, "retries": 4}},
          g.repo_probe("gateway", "k8s/conf.yaml", r'echo\.default')],
  sym=["gateway-http-200"], root=["gateway-fix-in-repo"], weights=W_SENIOR, slo=0.99,
  hints=["Grafana Explore (Dashboards tab) with the Loki datasource, or LogQL: filter the gateway pod logs for 'error'.",
         "nginx names the upstream it can't reach. Does that service exist? kubectl get svc.",
         "Fix the upstream hostname in the repo, restart, and watch the error rate fall in Loki."]))

for sc in O:
    emit(sc)
print("observability:", len(O))
