#!/usr/bin/env python3
"""Sim-driven content pass, wave B — observability-gated arrivals (PromQL/LogQL
symptoms), more categories, and senior/staff difficulty. Imports the wave-A
machinery."""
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

def loki_probe(id, query, min_lines=0, max_lines=3, since_m=1, timeout=10, retries=4):
    return {"id": id, "kind": "loki", "params": {
        "query": query, "min_lines": min_lines, "max_lines": max_lines,
        "since_m": since_m, "timeout_s": timeout, "retries": retries}}

S = []

# ---- 511 CPU saturation lands (CPUStarve), observability-gated diagnosis ----
cpu_app = deploy("scoring", replicas=1)
S.append(dict(sid="511-timed-cpu-obs", title="Scoring latency spikes mid-shift — CPU pegged, traffic flat",
  level="senior", minutes=35, project=P_CAP, issue_type="Incident", key="CAP-7022", prio="P1",
  labels=["cpu","observability","sim-clock","production-issue"], obs=True,
  ticket_title="Scoring CPU saturated mid-shift — runaway processes; request rate unchanged",
  summary="CPU saturates on the clock. Confirm from telemetry that it's NOT load, find the runaway processes, kill them, cap it.",
  body=bug_body(
    "Scoring p99 latency spiked mid-shift and CPU is pegged. Prometheus shows request rate flat — this isn't load, something is burning CPU inside the pod.",
    "Acme Retail primary cluster, namespace default; scoring. Prometheus scrapes cAdvisor.",
    ["Dashboards/PromQL: rate(container_cpu_usage_seconds_total{pod=~\"scoring.*\"}[1m]) — pegged; and confirm request rate is flat.",
     "exec + `ps -o args` or /proc: what is burning CPU?",
     "Kill the runaways; ensure a CPU limit caps the blast radius (codified)."],
    "no runaway CPU consumers; a CPU limit is set in the repo; readiness recovers.",
    "Kill the runaway processes and confirm the container declares a CPU limit in the repo."),
  tags=["cpu","observability","sim-clock"], repo="scoring", seed=7511,
  controllers=[timed("CPUStarve", 0.03, {"namespace":"default","pod_selector":"app=scoring","workers":2})],
  broken={"manifests/app.yaml": cpu_app},
  repo_files={"k8s/app.yaml": cpu_app, "README.md":"# scoring\nCPU limit MUST be set (guards runaway loops).\n"},
  solution={"00-kill.sh":"#!/bin/sh\nkubectl -n default rollout status deploy/scoring --timeout=120s\nkubectl -n default exec deploy/scoring -- sh -c \"pkill -f '[o]psim_cpuload' 2>/dev/null; rm -f /tmp/opsim-cpu.on; true\"\n"},
  repo_fix={"k8s/app.yaml": deploy("scoring", replicas=1).replace('limits: { cpu: "200m", memory: "128Mi" }','limits: { cpu: "200m", memory: "128Mi" }  # CPU limit enforced CAP-7022') + "---\n" + svc("scoring")},
  probes=[exec_probe("scoring-cpu-calm","! grep -lq '[o]psim_cpuload' /proc/[0-9]*/cmdline 2>/dev/null", sel="app=scoring"),
          ready_probe("scoring"),
          repo_probe("scoring","k8s/app.yaml", r'CPU limit enforced CAP-7022')],
  sym=["scoring-cpu-calm"], root=["scoring-fix-in-repo"], weights=W_SENIOR,
  hints=["Not load — confirm request rate is flat in Prometheus first.",
         "ps/proc inside the pod names the offenders.",
         "Kill them; commit a CPU limit so it can't run away again."]))

# ---- 521 dependency scaled mid-shift (ScaleTo), recurs without baseline pin ----
front521conf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: search-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://indexer.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
front521 = deploy("search", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                  volumes='      volumes:\n        - name: conf\n          configMap: { name: search-nginx }\n').replace('httpGet: { path: "/", port: 80 }','httpGet: { path: "/healthz", port: 80 }')
indexer = deploy("indexer") + "---\n" + svc("indexer")
S.append(dict(sid="521-timed-dep-scaled", title="Search 502s appear mid-shift — a dependency lost capacity",
  level="mid", minutes=30, project=P_NET, issue_type="Incident", key="NET-7030", prio="P1",
  labels=["kubernetes","dependency","sim-clock","autoscaler"],
  ticket_title="Search 502 mid-shift — indexer dependency dropped to zero on its own",
  summary="A dependency loses capacity on the clock (a stale autoscaler policy). Restore it and pin the baseline so it holds.",
  body=bug_body(
    "Search started 502ing partway through the shift. Search itself is healthy — it's the indexer dependency that lost capacity, with no deploy on the board.",
    "Acme Retail primary cluster, namespace default; search → indexer.",
    ["curl the search service — 502.",
     "kubectl get deploy indexer -w — when did it drop, and to what?",
     "Restore the baseline and pin it so a reconcile can't drop it again."],
    "indexer restored to baseline (2 replicas), search serving 200; baseline codified.",
    "Scale indexer back and pin the baseline in the repo (live-only recurs)."),
  tags=["kubernetes","sim-clock"], repo="search", seed=7521, recur=int(0.15*HOUR),
  controllers=[timed("ScaleTo", 0.03, {"namespace":"default","deployment":"indexer","replicas":0,"restore_replicas":2})],
  broken={"manifests/00-conf.yaml": front521conf, "manifests/05-indexer.yaml": indexer,
          "manifests/10-search.yaml": front521 + "---\n" + svc("search")},
  repo_files={"k8s/indexer.yaml": indexer, "k8s/search.yaml": front521 + "---\n" + svc("search"),
              "README.md":"# search\nBaseline: indexer >= 2 replicas.\n"},
  solution={"00-restore.sh":"#!/bin/sh\nkubectl -n default scale deploy/indexer --replicas=2\nkubectl -n default rollout status deploy/indexer --timeout=120s\n"},
  repo_fix={"k8s/indexer.yaml": deploy("indexer").replace("replicas: 2","replicas: 2  # baseline pinned NET-7030") + "---\n" + svc("indexer")},
  probes=[http_probe("search", timeout=6),
          ready_probe("indexer", assert_expr="status.readyReplicas >= 2"),
          repo_probe("search","k8s/indexer.yaml", r'pinned NET-7030', id="search-fix-in-repo")],
  sym=["search-http-200","indexer-ready"], root=["search-fix-in-repo"], weights=W_MID,
  hints=["Search is fine — what does it call? Watch that dependency with -w.",
         "The dependency dropped to zero on its own; restore the baseline.",
         "Pin the baseline in the repo — live-only scaling recurs."]))

# ---- 530 REL canary bad image rolls out mid-shift (PatchImage on canary) ----
stable530 = deploy("ranking", labels_extra=", track: stable") + "---\n" + svc("ranking")
canary530 = deploy("ranking-canary", replicas=1).replace("app: ranking-canary","app: ranking, track: canary").replace("matchLabels: { app: ranking, track: canary }","matchLabels: { app: ranking, track: canary }")
canary530 = deploy("ranking-canary", replicas=1).replace(
  "matchLabels: { app: ranking-canary }","matchLabels: { app: ranking, track: canary }").replace(
  "labels: { app: ranking-canary }\n    spec:","labels: { app: ranking, track: canary }\n    spec:").replace(
  "spec:\n  replicas: 1","spec:\n  strategy: { type: Recreate }\n  replicas: 1")
S.append(dict(sid="530-timed-canary-bad", title="Ranking canary goes bad mid-rollout — promotion blocked",
  level="senior", minutes=35, project=P_REL, issue_type="Incident", key="REL-7035", prio="P1",
  labels=["release","canary","sim-clock","progressive-delivery"],
  ticket_title="Ranking canary image went bad during rollout — promotion frozen, stable unaffected",
  summary="A canary image goes bad on the clock. Stable is fine; roll the canary back (or pull it) to unblock, and codify.",
  body=bug_body(
    "During a progressive rollout, the ranking canary (track=canary) started failing to pull its image mid-shift. Stable carries traffic; promotion is frozen until the canary is green or withdrawn.",
    "Acme Retail primary cluster, namespace default; canary pattern (shared service, track labels).",
    ["kubectl get pods -l app=ranking --show-labels -w — the canary track goes bad; when?",
     "describe the canary pod for the bad image.",
     "Roll the canary back to the known-good image and codify."],
    "canary track Ready on the known-good image (or cleanly withdrawn); stable never impacted; codified.",
    "Roll the canary image back and pin it in the repo."),
  tags=["release","canary","sim-clock"], repo="ranking", seed=7530,
  controllers=[timed("PatchImage", 0.03, {"namespace":"default","deployment":"ranking-canary","container":"ranking-canary","image":"acme/ranking:canary-broken","restore_image":"nginx:1.27-alpine"})],
  broken={"manifests/00-stable.yaml": stable530, "manifests/10-canary.yaml": canary530},
  repo_files={"k8s/canary.yaml": canary530, "README.md":"# ranking\nCanary pattern: both tracks share the ranking service (app=ranking).\n"},
  solution={"00-canary-rollback.yaml": canary530},
  repo_fix={"k8s/canary.yaml": canary530.replace("image: nginx:1.27-alpine","image: nginx:1.27-alpine  # canary pinned REL-7035")},
  probes=[http_probe("ranking"),
          ready_probe("ranking-canary", id="ranking-canary-ready"),
          repo_probe("ranking","k8s/canary.yaml", r'pinned REL-7035', id="ranking-fix-in-repo")],
  sym=["ranking-canary-ready"], root=["ranking-fix-in-repo"], weights=W_SENIOR,
  hints=["--show-labels -w separates the tracks and shows WHEN the canary went bad.",
         "The canary can't pull its image; roll it back to the known-good one.",
         "Green or gone — either way, pin the canary image in the repo."]))

# ---- 571 error-rate spike lands (bad upstream config via ApplyManifest), LogQL-gated ----
gw_good_conf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: edge-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://backend.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
gw_bad_conf = gw_good_conf.replace("backend.default.svc.cluster.local","gone.default.svc.cluster.local")
edge = deploy("edge", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
              volumes='      volumes:\n        - name: conf\n          configMap: { name: edge-nginx }\n').replace('httpGet: { path: "/", port: 80 }','httpGet: { path: "/healthz", port: 80 }')
backend_dep = deploy("backend") + "---\n" + svc("backend")
S.append(dict(sid="571-timed-error-spike", title="Edge error-log rate spikes mid-shift — upstream went missing",
  level="senior", minutes=35, project=P_NET, issue_type="Incident", key="NET-7041", prio="P1",
  labels=["observability","loki","logql","sim-clock","production-issue"], obs=True,
  ticket_title="Edge error-log rate spiking since mid-shift — find the cause in Loki",
  summary="A config change points the edge at a dead upstream on the clock; error logs flood. Diagnose in Loki/LogQL, fix the upstream, watch the rate fall.",
  body=bug_body(
    "Loki alerting shows the edge's error-log rate spiking since mid-shift. Users report intermittent failures. The cause is in the logs — use LogQL.",
    "Acme Retail primary cluster, namespace default; Loki ingests pod logs via promtail.",
    ["Grafana Explore / LogQL: {namespace=\"default\",pod=~\"edge.*\"} |= \"error\" — read what nginx complains about.",
     "The upstream it names cannot be resolved. Which service should it be?",
     "Fix the upstream in the repo config, roll out; the error rate should collapse."],
    "the edge proxies to a real upstream, 200 end to end, and the Loki error rate returns to baseline; codified.",
    "Fix the upstream hostname in the repo, roll out, confirm the Loki rate drops."),
  tags=["observability","logql","sim-clock"], repo="edge", seed=7571,
  controllers=[timed("ApplyManifest", 0.03, {"manifest": gw_bad_conf, "revert_manifest": gw_good_conf})],
  broken={"manifests/00-conf.yaml": gw_good_conf, "manifests/05-backend.yaml": backend_dep,
          "manifests/10-edge.yaml": edge + "---\n" + svc("edge")},
  repo_files={"k8s/conf.yaml": gw_good_conf, "k8s/edge.yaml": edge + "---\n" + svc("edge"),
              "README.md":"# edge\nProxies to the backend service.\n"},
  solution={"00-conf-fixed.yaml": gw_good_conf,
            "99-restart.sh":"#!/bin/sh\nkubectl -n default rollout restart deploy/edge\nkubectl -n default rollout status deploy/edge --timeout=120s\n"},
  repo_fix={"k8s/conf.yaml": gw_good_conf.replace("backend.default.svc.cluster.local","backend.default.svc.cluster.local  # upstream fixed NET-7041")},
  probes=[http_probe("edge", timeout=6),
          loki_probe("edge-errors-low", '{namespace="default",pod=~"edge.*"} |= "error"'),
          repo_probe("edge","k8s/conf.yaml", r'upstream fixed NET-7041', id="edge-fix-in-repo")],
  sym=["edge-http-200"], root=["edge-fix-in-repo"], weights=W_SENIOR,
  hints=["LogQL on the edge pod logs for 'error' — nginx names the dead upstream.",
         "That upstream doesn't exist; point it at the real backend service.",
         "Fix the repo config, roll out, watch the Loki error rate fall."]))

# ---- 502 required env drop on a JVM-style boot check + recurs (ApplyManifest) ----
good502 = app("gateway-cfg")
bad502 = deploy("gateway-cfg", command='          command: ["/bin/sh","-c"]\n          args:\n            - |\n              echo "FATAL: feature flags service unreachable" >&2; exit 1\n', probes=False) + "---\n" + svc("gateway-cfg")
S.append(dict(sid="502-timed-startup-break", title="Gateway-cfg crash-loops after a mid-shift change",
  level="mid", minutes=25, project=P_OPS, issue_type="Incident", key="OPS-7009", prio="P2",
  labels=["kubernetes","sim-clock","crashloopbackoff","configuration"],
  ticket_title="gateway-cfg CrashLoopBackOff appeared mid-shift — a change broke startup",
  summary="A change lands on the clock and breaks the startup command. Roll it back and codify.",
  body=bug_body(
    "gateway-cfg was healthy, then began crash-looping. The pods print a FATAL at startup. No deploy is on the board — a live change broke the boot command.",
    "Acme Retail primary cluster, namespace default; gateway-cfg.",
    ["kubectl get pods -l app=gateway-cfg -w — catch the CrashLoop transition.",
     "kubectl logs <pod> --previous — the FATAL.",
     "Roll the workload back to its known-good spec and codify."],
    "gateway-cfg on its known-good spec, 2/2 Ready, HTTP 200; codified.",
    "Restore the good spec and commit it."),
  tags=["kubernetes","sim-clock"], repo="gateway-cfg", seed=7502, recur=int(0.15*HOUR),
  controllers=[timed("ApplyManifest", 0.03, {"manifest": bad502, "revert_manifest": good502})],
  broken={"manifests/app.yaml": good502},
  repo_files={"k8s/app.yaml": good502, "README.md":"# gateway-cfg\nKnown-good spec serves on /.\n"},
  solution={"00-restore.yaml": good502},
  repo_fix={"k8s/app.yaml": deploy("gateway-cfg").replace("image: nginx:1.27-alpine","image: nginx:1.27-alpine  # known-good OPS-7009") + "---\n" + svc("gateway-cfg")},
  probes=[http_probe("gateway-cfg"), ready_probe("gateway-cfg"),
          repo_probe("gateway-cfg","k8s/app.yaml", r'known-good OPS-7009')],
  sym=["gateway-cfg-http-200","gateway-cfg-ready"], root=["gateway-cfg-fix-in-repo"], weights=W_MID,
  hints=["Broken mid-shift — watch for the CrashLoop transition.",
         "Previous logs show the FATAL; roll back to the known-good spec.",
         "Commit the good spec so a reconcile can't re-break it."]))

if __name__ == "__main__":
    for sc in S:
        emit(sc)
    print("sim-driven wave B:", len(S))
