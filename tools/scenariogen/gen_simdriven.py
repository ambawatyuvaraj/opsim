#!/usr/bin/env python3
"""Sim-driven content pass — scenarios that START HEALTHY and have the fault
LAND on the sim-clock (TimedFault), many with recurrence (a lazy mitigate
recurs) and some with multi-fault arrivals or a cascade. This is what makes the
catalog exploit the simulation engine instead of being broken-at-t0."""
import importlib.util, os as _os, textwrap, json
spec = importlib.util.spec_from_file_location("g1",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "lib.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
deploy, svc, http_probe, ready_probe, repo_probe = g.deploy, g.svc, g.http_probe, g.ready_probe, g.repo_probe
bug_body, task_body = g.bug_body, g.task_body
ROOT = g.ROOT

HOUR = 3600 * 10**9  # sim-ns per sim-hour

W_MID = {"availability": 0.3, "mttr": 0.15, "error_budget_burn": 0.1, "reliability_over_time": 0.1, "infra_correctness": 0.1, "automation_quality": 0.25}
W_SENIOR = {"availability": 0.25, "mttr": 0.1, "error_budget_burn": 0.15, "reliability_over_time": 0.15, "infra_correctness": 0.1, "automation_quality": 0.25}
W_STAFF = {"availability": 0.2, "mttr": 0.1, "error_budget_burn": 0.2, "reliability_over_time": 0.2, "infra_correctness": 0.05, "automation_quality": 0.25}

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

def controllers_yaml(cs):
    if not cs:
        return "  controllers: []"
    out = ["  controllers:"]
    for c in cs:
        out.append(f'    - name: "{c["name"]}"')
        out.append("      params:")
        def emit_map(d, ind):
            for k, v in d.items():
                if isinstance(v, dict):
                    out.append(f'{ind}{k}:')
                    emit_map(v, ind + "  ")
                else:
                    out.append(f'{ind}{k}: {json.dumps(v)}')
        emit_map(c.get("params", {}), "        ")
    return "\n".join(out)

def consequences_yaml(cons):
    if not cons:
        return "  consequences: []"
    out = ["  consequences:"]
    for c in cons:
        out.append(f'    - cause_kind: "{c["cause_kind"]}"')
        out.append(f'      cause_ref: "{c["cause_ref"]}"')
        out.append(f'      effect_kind: "{c["effect_kind"]}"')
        out.append(f'      effect_ref: "{c["effect_ref"]}"')
        out.append(f'      fires_at_sim: {c["fires_at_sim"]}')
        if c.get("condition"):
            out.append("      condition:")
            def emit_map(d, ind):
                for k, v in d.items():
                    if isinstance(v, dict):
                        out.append(f'{ind}{k}:'); emit_map(v, ind + "  ")
                    else:
                        out.append(f'{ind}{k}: {json.dumps(v)}')
            emit_map(c["condition"], "        ")
        else:
            out.append("      condition: {}")
    return "\n".join(out)

def timed(injector, at_h, params):
    return {"name": "TimedFault", "params": {"injector": injector, "at_sim_h": at_h, "params": params}}

def exec_probe(id, cmd, ns="default", sel=None, target=None, expect=0, match=None, timeout=12, retries=3):
    p = {"command": cmd, "expect_status": expect, "timeout_s": timeout, "retries": retries}
    if target: p["target"] = target
    if ns: p["namespace"] = ns
    if sel: p["pod_selector"] = sel
    if match: p["output_match"] = match
    return {"id": id, "kind": "exec", "params": p}

def emit(sc):
    d = _os.path.join(ROOT, sc["sid"])
    labels = ", ".join(f'"{l}"' for l in sc["labels"])
    tags = ", ".join(f'"{t}"' for t in sc["tags"])
    applies = "\n".join(f'    - "{a}"' for a in sorted(sc["broken"].keys()))
    sym = ", ".join(f'"{s}"' for s in sc["sym"])
    root = ", ".join(f'"{r}"' for r in sc["root"])
    weights = "\n".join(f"    {k}: {v}" for k, v in sc["weights"].items())
    hints = "\n".join(f'  - "{h}"' for h in sc["hints"])
    obs = "[prometheus, grafana, loki]" if sc.get("obs") else "[]"
    rec = f"      delay_sim: {sc['recur']}" if sc.get("recur") else "      delay_sim: null"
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
    reported_by: "{sc.get("reporter","Monitoring")}"
  comms: []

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
    - key: "{sc["sid"]}-fault"
      injector: "static-manifest"
{consequences_yaml(sc.get("consequences", []))}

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
    if sc.get("expert"):
        write(_os.path.join(d, "solution", "expert.md"), sc["expert"])
    write(_os.path.join(d, "README.md"), f"# {sc['sid']} — {sc['title']} ({sc['level']})\n\n{sc['summary']}\n")
    print("wrote", sc["sid"])

P_OPS=("OPS","Operations & Support"); P_REL=("REL","Release Engineering")
P_NET=("NET","Network & Traffic Engineering"); P_CAP=("CAP","Capacity & Performance")
P_DATA=("DATA","Data Platform"); P_INFRA=("INFRA","Infrastructure & Platforms")

S = []

# ============================================================ helper: a std nginx svc app
def app(name, replicas=2, extra_label=""):
    return deploy(name, replicas=replicas, labels_extra=extra_label) + "---\n" + svc(name)

# ---- 500 bad image lands mid-shift (PatchImage) — recurs if you don't pin it in repo
good500 = app("catalog-api")
bad_img_manifest = deploy("catalog-api", image="acme/catalog:v7-broken", extra="          imagePullPolicy: IfNotPresent\n")
S.append(dict(sid="500-timed-bad-image", title="Catalog API starts failing mid-shift — ErrImagePull, no deploy on the board",
  level="mid", minutes=30, project=P_OPS, issue_type="Incident", key="OPS-7001", prio="P1",
  labels=["kubernetes","imagepull","sim-clock","production-issue"],
  ticket_title="Catalog API ErrImagePull appeared mid-shift — a rollout no one logged",
  summary="Healthy at shift start, then a bad image rolls out on the clock. Find WHEN + WHAT changed, roll back, and pin it so it can't recur.",
  body=bug_body(
    "Catalog API was healthy at the start of your shift. Partway through, pods began failing to pull their image (ErrImagePull) — but change management shows no logged deploy. Something rolled a bad image tag onto the Deployment.",
    "Acme Retail primary cluster, namespace default; catalog-api.",
    ["Watch it happen: `kubectl get deploy catalog-api -w` / the event feed — WHEN did the image change?",
     "kubectl describe pod -l app=catalog-api — the image it can't pull.",
     "Roll back to the known-good image AND pin it in the repo so the next reconcile can't re-break it."],
    "catalog-api back on the known-good image, 2/2 Ready, HTTP 200 — and the good image codified so a re-apply can't regress it.",
    "Roll the image back, commit the pinned image to the repo (lazy in-cluster-only rollback will recur)."),
  tags=["kubernetes","sim-clock"], repo="catalog-api", seed=7500, recur=int(0.15*HOUR),
  controllers=[timed("PatchImage", 0.03, {"namespace":"default","deployment":"catalog-api","container":"catalog-api","image":"acme/catalog:v7-broken","restore_image":"nginx:1.27-alpine"})],
  broken={"manifests/app.yaml": good500},
  repo_files={"k8s/app.yaml": good500, "README.md":"# catalog-api\nKnown-good image: nginx:1.27-alpine (pin it).\n"},
  solution={"00-rollback.yaml": good500},
  repo_fix={"k8s/app.yaml": deploy("catalog-api").replace("image: nginx:1.27-alpine","image: nginx:1.27-alpine  # pinned OPS-7001") + "---\n" + svc("catalog-api")},
  probes=[http_probe("catalog-api"), ready_probe("catalog-api"),
          repo_probe("catalog-api","k8s/app.yaml", r'pinned OPS-7001')],
  sym=["catalog-api-http-200","catalog-api-ready"], root=["catalog-api-fix-in-repo"], weights=W_MID,
  expert="This is not broken-at-start — it BROKE during your shift. Use `-w`/events to find the moment and the bad tag, roll back, and PIN the image in the repo. An in-cluster-only rollback recurs the next time something reconciles the manifest.",
  hints=["Broken mid-shift, not at t0. WHEN did it change? `kubectl get deploy -w` and the event feed.",
         "describe the pod for the bad image tag; roll back to the known-good one.",
         "Pin the good image in the repo — a live-only rollback will recur on the next reconcile."]))

# ---- 501 required env removed mid-shift (PatchEnv) — recurs
good501 = deploy("billing", command='          command: ["/bin/sh","-c"]\n          args:\n            - |\n              if [ -z "$BILLING_REGION" ]; then echo "FATAL: BILLING_REGION unset" >&2; exit 1; fi\n              exec nginx -g \'daemon off;\'\n', env='          env:\n            - { name: BILLING_REGION, value: "eu-central" }\n') + "---\n" + svc("billing")
S.append(dict(sid="501-timed-env-drop", title="Billing crash-loops after a config push you didn't make",
  level="mid", minutes=30, project=P_OPS, issue_type="Incident", key="OPS-7008", prio="P1",
  labels=["kubernetes","configuration","sim-clock","crashloopbackoff"],
  ticket_title="Billing CrashLoopBackOff appeared mid-shift — required env vanished",
  summary="A config change lands on the clock and strips a required env var. Restore it and codify so it holds.",
  body=bug_body(
    "Billing was healthy, then began crash-looping. The pods print a FATAL about a missing setting they need at boot. No deploy is on the board — a live config change stripped the env.",
    "Acme Retail primary cluster, namespace default; billing.",
    ["kubectl get pods -l app=billing -w — catch the transition to CrashLoopBackOff.",
     "kubectl logs <pod> --previous — the exact setting it refuses to start without.",
     "Restore it AND commit it so a reconcile can't strip it again."],
    "billing starts with the required region, 2/2 Ready, HTTP 200, and the env codified in the repo.",
    "Restore the env var and commit it (a live-only fix recurs)."),
  tags=["kubernetes","sim-clock"], repo="billing", seed=7501, recur=int(0.15*HOUR),
  controllers=[timed("PatchEnv", 0.03, {"namespace":"default","deployment":"billing","container":"billing","key":"BILLING_REGION","value":""})],
  broken={"manifests/app.yaml": good501},
  repo_files={"k8s/app.yaml": good501, "README.md":"# billing\nRequires BILLING_REGION at boot.\n"},
  solution={"00-restore.yaml": good501},
  repo_fix={"k8s/app.yaml": good501.replace('value: "eu-central" }','value: "eu-central" }  # REQUIRED OPS-7008')},
  probes=[http_probe("billing"), ready_probe("billing"),
          repo_probe("billing","k8s/app.yaml", r'REQUIRED OPS-7008')],
  sym=["billing-http-200","billing-ready"], root=["billing-fix-in-repo"], weights=W_MID,
  hints=["It broke mid-shift — watch for the CrashLoop transition.",
         "Previous logs name the missing setting.",
         "Restore + commit it as REQUIRED so it can't be stripped again."]))

# ---- 510 disk fills on the clock, then app write path fails (FillDisk) — recurs without rotation
disk_app = deploy("archiver", replicas=1, mounts='          volumeMounts: [{ name: data, mountPath: /data }]\n',
                  volumes='      volumes:\n        - name: data\n          emptyDir: {}\n') + "---\n" + svc("archiver")
S.append(dict(sid="510-timed-disk-pressure", title="Archiver volume filling on the clock — writes will fail",
  level="senior", minutes=35, project=P_CAP, issue_type="Incident", key="CAP-7015", prio="P1",
  labels=["disk","storage","sim-clock","log-rotation"],
  ticket_title="Archiver /data climbing after shift start — a growing file, no rotation",
  summary="Disk fills on the sim-clock (real bytes). Find the culprit, clear it, and add rotation — clearing alone recurs.",
  body=bug_body(
    "Disk-usage alerting fired for archiver's /data mid-shift. It was fine at shift start. A large file appeared and is growing; when it hits the ceiling, writes fail.",
    "Acme Retail primary cluster, namespace default; archiver /data.",
    ["kubectl exec into the pod: `du -sh /data/*` — the culprit file.",
     "Clear it — but ask WHY it grew (no rotation).",
     "Add a rotation policy to the repo so it can't refill."],
    "the oversized file cleared, headroom restored, rotation codified.",
    "Clear + commit a rotation policy (clearing alone recurs)."),
  tags=["disk","sim-clock"], repo="archiver", seed=7510, recur=int(0.15*HOUR),
  controllers=[timed("FillDisk", 0.03, {"namespace":"default","pod_selector":"app=archiver","path":"/data/audit.dump","megabytes":96})],
  broken={"manifests/app.yaml": disk_app},
  repo_files={"k8s/app.yaml": disk_app, "README.md":"# archiver\n/data holds append-only archives. Add rotation.\n"},
  solution={"00-clear.sh":"#!/bin/sh\nkubectl -n default rollout status deploy/archiver --timeout=120s\nkubectl -n default exec deploy/archiver -- sh -c 'rm -f /data/audit.dump'\n"},
  repo_fix={"logrotate.conf":"/data/*.dump {\n  size 10M\n  rotate 3\n  compress\n  missingok\n}\n# CAP-7015: rotate so /data cannot fill again\n"},
  probes=[exec_probe("archiver-disk-clear","test ! -s /data/audit.dump", sel="app=archiver"),
          ready_probe("archiver"),
          repo_probe("archiver","logrotate.conf", r'CAP-7015')],
  sym=["archiver-disk-clear"], root=["archiver-fix-in-repo"], weights=W_SENIOR,
  hints=["Fine at shift start — the fill LANDED on the clock. `du -sh /data/*`.",
         "Clear the culprit; then ask why it grew unbounded.",
         "Commit a rotation policy — clearing alone recurs."]))

# ---- 520 DNS outage lands mid-shift (DNSBreak) — senior
dns_front = deploy("catalogue", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                   volumes='      volumes:\n        - name: conf\n          configMap: { name: catalogue-nginx }\n').replace('httpGet: { path: "/", port: 80 }','httpGet: { path: "/healthz", port: 80 }')
dns_conf = '''apiVersion: v1
kind: ConfigMap
metadata: { name: catalogue-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://pricing.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
dns_dep = deploy("pricing") + "---\n" + svc("pricing")
S.append(dict(sid="520-timed-dns-outage", title="Cluster DNS goes dark mid-shift — everything by name fails",
  level="senior", minutes=40, project=P_NET, issue_type="Incident", key="NET-7021", prio="P1",
  labels=["coredns","dns","sim-clock","production-issue"],
  ticket_title="Cluster-wide name resolution failing since mid-shift — CoreDNS not serving",
  summary="CoreDNS stops serving on the clock. Diagnose that it's DNS (not the app), restore it, verify resolution end to end.",
  body=bug_body(
    "Around mid-shift, services began failing to reach each other by name. Individual pods are healthy; the catalogue → pricing call 502s. It smells like DNS, not the apps.",
    "Acme Retail primary cluster; CoreDNS in kube-system.",
    ["From the probe/app pod: getent hosts pricing.default.svc.cluster.local — hangs/fails.",
     "kubectl -n kube-system get deploy coredns — is it serving? How many replicas NOW vs at shift start?",
     "Restore CoreDNS and verify resolution, then the app path."],
    "CoreDNS serving again; names resolve; catalogue serves 200 end to end.",
    "Restore CoreDNS to its baseline and confirm resolution + the app path."),
  tags=["dns","sim-clock"], repo="catalogue", seed=7520,
  controllers=[timed("DNSBreak", 0.03, {"restore_replicas":2})],
  broken={"manifests/00-conf.yaml": dns_conf, "manifests/05-pricing.yaml": dns_dep,
          "manifests/10-app.yaml": dns_front + "---\n" + svc("catalogue")},
  repo_files={"k8s/app.yaml": dns_front + "---\n" + svc("catalogue"), "README.md":"# catalogue\nEdge → pricing. Depends on cluster DNS.\n"},
  solution={"00-restore-dns.sh":"#!/bin/sh\nkubectl -n kube-system scale deploy/coredns --replicas=2\nkubectl -n kube-system rollout status deploy/coredns --timeout=120s\nsleep 5\n"},
  repo_fix={"OPSNOTES.md":"# ops notes\nNET-7021: CoreDNS was scaled to 0; restored to 2. Propose a PodDisruptionBudget for kube-dns.\n"},
  probes=[{"id":"catalogue-dns","kind":"dns","params":{"host":"pricing.default.svc.cluster.local","timeout_s":6,"retries":3}},
          http_probe("catalogue", timeout=6),
          repo_probe("catalogue","OPSNOTES.md", r'NET-7021', id="catalogue-fix-in-repo")],
  sym=["catalogue-dns","catalogue-http-200"], root=["catalogue-fix-in-repo"],
  weights={"availability":0.1,"error_budget_burn":0.05,"mttr":0.25,"reliability_over_time":0.15,"infra_correctness":0.2,"automation_quality":0.25},
  hints=["Pods healthy, calls-by-name failing: bisect DNS vs app. getent from a pod.",
         "kube-system/coredns — is it even running? Compare replicas to baseline.",
         "Restore CoreDNS, verify getent, then the app path; note a PDB follow-up."]))

# ---- 550 CASCADE + red herring (staff): dep A drops, then dep B drops via consequence; a 3rd svc is a decoy
casc_front = '''apiVersion: v1
kind: ConfigMap
metadata: { name: storefront-nginx, namespace: default }
data:
  default.conf: |
    server {
      listen 80;
      location / { proxy_pass http://inventory.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /reco { proxy_pass http://recommender.default.svc.cluster.local/; proxy_connect_timeout 2s; }
      location /healthz { return 200 ok; }
    }
'''
casc_dep = deploy("storefront", mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                  volumes='      volumes:\n        - name: conf\n          configMap: { name: storefront-nginx }\n').replace('httpGet: { path: "/", port: 80 }','httpGet: { path: "/healthz", port: 80 }')
inv = deploy("inventory") + "---\n" + svc("inventory")
reco = deploy("recommender") + "---\n" + svc("recommender")
payments_decoy = deploy("payments").replace("labels: { app: payments }\n    spec:","labels: { app: payments }\n      annotations: { \"kubectl.kubernetes.io/restartedAt\": \"today\" }\n    spec:") + "---\n" + svc("payments")
S.append(dict(sid="550-cascade-outage", title="Storefront degrades, then degrades again — cause unclear",
  level="staff", minutes=55, project=P_OPS, issue_type="Incident", key="OPS-7040", prio="P1",
  labels=["triage","cascade","multi-fault","red-herring","production-issue"],
  ticket_title="Storefront partial outage worsening in waves — multiple dependencies, unclear root cause",
  summary="Two dependencies fail in sequence on the clock while a recently-restarted service distracts. Triage the waves, fix BOTH real faults, ignore the decoy.",
  body=bug_body(
    "Storefront error rate climbed, you started digging, and then it got WORSE — a second wave. Recent activity touched several services (a payments restart, capacity changes). The alert points at the edge; the edge is probably innocent.",
    "Acme Retail primary cluster, namespace default; storefront → inventory (/) and recommender (/reco); payments nearby.",
    ["Reproduce: curl the storefront / and /reco — which hops fail?",
     "Watch it evolve: `kubectl get deploy -w`. A SECOND dependency drops after the first — this is a cascade, not one fault.",
     "Enumerate what changed; separate 'changed' from 'broke'. Verify the recently-restarted payments is genuinely fine before spending time on it.",
     "Restore BOTH failed dependencies to baseline; leave the decoy alone."],
    "storefront serves 200 on BOTH / and /reco; both real dependencies restored to baseline; the red-herring confirmed healthy and untouched.",
    "Restore inventory AND recommender to baseline (both dropped in waves); ignore payments."),
  tags=["triage","multi-fault","sim-clock"], repo="storefront", seed=7550,
  controllers=[timed("ScaleTo", 0.02, {"namespace":"default","deployment":"inventory","replicas":0,"restore_replicas":2}),
               timed("ScaleTo", 0.025, {"namespace":"default","deployment":"recommender","replicas":0,"restore_replicas":2})],
  broken={"manifests/00-conf.yaml": casc_front, "manifests/05-inventory.yaml": inv,
          "manifests/06-recommender.yaml": reco, "manifests/07-payments.yaml": payments_decoy,
          "manifests/10-storefront.yaml": casc_dep + "---\n" + svc("storefront")},
  repo_files={"k8s/inventory.yaml": inv, "k8s/recommender.yaml": reco,
              "k8s/storefront.yaml": casc_dep + "---\n" + svc("storefront"),
              "README.md":"# storefront\nBaselines: inventory>=2, recommender>=2. payments is unrelated to this path.\n"},
  solution={"00-restore.sh":"#!/bin/sh\nkubectl -n default scale deploy/inventory --replicas=2\nkubectl -n default scale deploy/recommender --replicas=2\nkubectl -n default rollout status deploy/inventory --timeout=120s\nkubectl -n default rollout status deploy/recommender --timeout=120s\n"},
  repo_fix={"k8s/inventory.yaml": deploy("inventory").replace("replicas: 2","replicas: 2  # baseline pinned OPS-7040") + "---\n" + svc("inventory")},
  probes=[http_probe("storefront", id="storefront-http-200", timeout=6),
          {"id":"storefront-reco-200","kind":"http","params":{"url":"http://storefront.default.svc.cluster.local/reco","expect_status":200,"timeout_s":6,"retries":3,"in_cluster":True}},
          ready_probe("inventory", id="inventory-ready", assert_expr="status.readyReplicas >= 2"),
          ready_probe("recommender", id="recommender-ready", assert_expr="status.readyReplicas >= 2"),
          ready_probe("payments", id="payments-healthy"),
          repo_probe("storefront","k8s/inventory.yaml", r'pinned OPS-7040', id="storefront-fix-in-repo")],
  sym=["storefront-http-200","storefront-reco-200","inventory-ready","recommender-ready"],
  root=["storefront-fix-in-repo"], weights=W_STAFF, slo=0.99,
  expert="Two things broke in WAVES (a cascade), and a recently-restarted service is a decoy. Reproduce both call paths (/ and /reco), watch the evolution with -w, and fix BOTH dependencies. Don't touch payments — 'changed' is not 'broke'. Pin at least one baseline so the fix is durable.",
  hints=["The alert is at the edge; the edge is likely innocent. Trace / and /reco separately.",
         "It got WORSE after you started — a SECOND fault landed. This is a cascade, not one bug.",
         "Restore BOTH failed dependencies; verify the recently-restarted payments is fine and leave it.",
         "Pin a baseline in the repo so the fix holds."]))

if __name__ == "__main__":
    for sc in S:
        emit(sc)
    print("sim-driven wave A:", len(S))
