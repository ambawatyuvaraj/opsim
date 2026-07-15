#!/usr/bin/env python3
"""Catalog wave 2 — Kubernetes scenarios for OPS/REL/NET/CAP/DATA.
Every scenario: genuinely broken manifests, seeded repo, detailed Jira-style
ticket, solution per harness convention (yaml delete+apply, *.sh run with
KUBECONFIG, repo-fix/ committed). Self-contained; shares the yaml template
with gen_scenarios.py by construction."""
import os, textwrap, json

import os as _os
ROOT = _os.path.join(_os.path.dirname(_os.path.dirname(_os.path.dirname(_os.path.abspath(__file__)))), "scenarios")

def write(path, content):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(content)

def yaml_probes(probes):
    out = []
    for pr in probes:
        params = "\n".join(f"        {k}: {json.dumps(v)}" for k, v in pr["params"].items())
        out.append(f'    - id: "{pr["id"]}"\n      kind: "{pr["kind"]}"\n      params:\n{params}')
    return "\n".join(out)

def scenario_yaml(sc):
    hints_yaml = "\n".join(f'  - "{h}"' for h in sc["hints"])
    labels_yaml = ", ".join(f'"{l}"' for l in sc["labels"])
    tags_yaml = ", ".join(f'"{t}"' for t in sc["tags"])
    applies_yaml = "\n".join(f'    - "{a}"' for a in sorted(sc["broken"].keys()))
    sym_yaml = ", ".join(f'"{s}"' for s in sc["sym"])
    root_yaml = ", ".join(f'"{r}"' for r in sc["root"])
    weights_yaml = "\n".join(f"    {k}: {v}" for k, v in sc["weights"].items())
    aws_line = "\n  aws: true" if sc.get("aws") else ""
    obs = "[]" if sc.get("no_obs") else "[prometheus, grafana, loki]"
    return f'''apiVersion: opsim.dev/v1
kind: Scenario

metadata:
  id: "{sc["sid"]}"
  title: "{sc["title"]}"
  level: {sc["level"]}
  roles: ["devops", "sre"]
  estimated_minutes: {sc["minutes"]}
  summary: "{sc["summary"]}"
  tags: [{tags_yaml}]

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
    labels: [{labels_yaml}]
    body: |
{textwrap.indent(sc["body"].strip(), "      ")}
    reported_by: "{sc.get("reporter", "Support")}"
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
{applies_yaml}{aws_line}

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
    symptom_probes: [{sym_yaml}]
    root_cause_probes: [{root_yaml}]
    recurrence:
      delay_sim: null

evaluation:
  probes:
{yaml_probes(sc["probes"])}
  weights:
{weights_yaml}

hints:
{hints_yaml}
'''

def emit(sc):
    d = os.path.join(ROOT, sc["sid"])
    write(os.path.join(d, "scenario.yaml"), scenario_yaml(sc))
    for rel, content in sc["broken"].items():
        write(os.path.join(d, rel), content)
    for rel, content in sc.get("repo_files", {}).items():
        write(os.path.join(d, "repo", sc["repo"], rel), content)
    for rel, content in sc.get("solution", {}).items():
        p = os.path.join(d, "solution", rel)
        write(p, content)
        if rel.endswith(".sh"):
            os.chmod(p, 0o755)
    for rel, content in sc.get("repo_fix", {}).items():
        write(os.path.join(d, "solution", "repo-fix", sc["repo"], rel), content)
    write(os.path.join(d, "README.md"),
          f"# {sc['sid']} — {sc['title']} ({sc['level']})\n\n{sc['summary']}\n")
    print("wrote", sc["sid"])

# ---------------------------------------------------------------- building blocks

def deploy(name, image="nginx:1.27-alpine", replicas=2, port=80, extra="", env="",
           command="", probes=True, resources=None, volumes="", mounts="",
           init="", labels_extra="", namespace="default", paused=""):
    resources = resources if resources is not None else \
        '            requests: { cpu: "25m", memory: "32Mi" }\n            limits: { cpu: "200m", memory: "128Mi" }'
    rp = f'''          readinessProbe:
            httpGet: {{ path: "/", port: {port} }}
            initialDelaySeconds: 2
            periodSeconds: 3
            failureThreshold: 2
''' if probes else ""
    return f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: {namespace}
  labels: {{ app: {name} }}
spec:{paused}
  replicas: {replicas}
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name}{labels_extra} }}
    spec:
{init}      containers:
        - name: {name}
          image: {image}
{command}          ports: [{{ containerPort: {port} }}]
{env}{mounts}{rp}          resources:
{resources}
{extra}{volumes}'''

def svc(name, selector=None, port=80, target=80, namespace="default", proto="TCP",
        extra=""):
    selector = selector or name
    return f'''apiVersion: v1
kind: Service
metadata:
  name: {name}
  namespace: {namespace}
  labels: {{ app: {name} }}
spec:{extra}
  selector: {{ app: {selector} }}
  ports:
    - {{ name: http, port: {port}, targetPort: {target}, protocol: {proto} }}
  type: ClusterIP
'''

def http_probe(name, id=None, url=None, timeout=4):
    return {"id": id or f"{name}-http-200", "kind": "http", "params": {
        "url": url or f"http://{name}.default.svc.cluster.local/", "expect_status": 200,
        "timeout_s": timeout, "retries": 3, "in_cluster": True}}

def ready_probe(name, id=None, assert_expr=None, namespace="default"):
    return {"id": id or f"{name}-ready", "kind": "k8s-resource", "params": {
        "group": "apps", "version": "v1", "resource": "deployments",
        "name": name, "namespace": namespace,
        "assert": assert_expr or "status.readyReplicas == spec.replicas",
        "retries": 3, "timeout_s": 8}}

def repo_probe(repo, file, must_match, id=None):
    return {"id": id or f"{repo}-fix-in-repo", "kind": "repo-check", "params": {
        "repo": repo, "file": file, "must_match": must_match}}

W_BUG_INTERN = {"availability": 0.5, "mttr": 0.2, "infra_correctness": 0.2, "automation_quality": 0.1}
W_BUG_JUNIOR = {"availability": 0.4, "mttr": 0.2, "infra_correctness": 0.2, "automation_quality": 0.2}
W_BUG_MID    = {"availability": 0.3, "mttr": 0.15, "error_budget_burn": 0.1,
                "infra_correctness": 0.2, "automation_quality": 0.25}
W_SENIOR     = {"availability": 0.25, "mttr": 0.1, "error_budget_burn": 0.15,
                "reliability_over_time": 0.1, "infra_correctness": 0.15, "automation_quality": 0.25}

def bug_body(issue, env, steps, expected, remediation):
    steps_txt = "\n".join(f"{i+1}. {s}" for i, s in enumerate(steps))
    return f'''Issue: {issue}

Environment: {env}

Steps to Reproduce / Logs:
{steps_txt}

Expected Behavior: {expected}

Immediate Remediation Required: {remediation}'''

def task_body(objective, context, reqs):
    reqs_txt = "\n".join(f"- {r}" for r in reqs)
    return f'''Objective: {objective}

Context: {context}

Technical Requirements:
{reqs_txt}'''

S = []

# ================================================================ OPS (8 new)

# 041 — wrong CLI flag
name = "session-svc"
bad_cmd = '''          command: ["nginx", "--worker-processes", "auto", "-g", "daemon off;"]
'''
good_cmd = '''          command: ["nginx", "-g", "daemon off;"]
'''
b = deploy(name, command=bad_cmd); g = deploy(name, command=good_cmd)
S.append(dict(sid="041-bad-flag", title="Session service dies instantly after 'performance tuning'",
  level="intern", minutes=20, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4941", prio="P2", labels=["kubernetes","crashloopbackoff","container-args"],
  ticket_title="Session service CrashLoopBackOff — exits immediately on start",
  summary="A tuning change added a flag the binary does not accept. Containers exit before serving a byte.",
  body=bug_body(
    "The session service crash-loops since change #7952 ('nginx perf tuning'). Containers exit within a second of starting.",
    "Acme Retail primary cluster, namespace default, service session-svc:80.",
    ["kubectl get pods -l app=session-svc — CrashLoopBackOff, restarts climbing.",
     "kubectl logs <pod> --previous — the binary rejects how it was invoked. Read the first line.",
     "Compare the container command against the flags this nginx build actually supports."],
    "pods Ready 2/2 and serving HTTP 200; container command valid for the shipped binary.",
    "Restore a valid startup command, roll out, and commit the corrected manifest."),
  tags=["kubernetes","crashloopbackoff"], repo=name, seed=2041,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nDeployed from k8s/.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'command: \["nginx", "-g"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["Restarts with exit code ≠ 0 in under a second: the process never came up. What did it print?",
         "kubectl logs --previous shows the binary complaining about its invocation.",
         "The tuning change added a flag this nginx doesn't accept. Fix the command, redeploy, commit."]))

# 042 — readiness wrong path
name = "loyalty"
b = deploy(name).replace('httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz/live", port: 80 }')
g = deploy(name)
S.append(dict(sid="042-readiness-path", title="Loyalty pods run forever but never take traffic",
  level="intern", minutes=20, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4948", prio="P2", labels=["kubernetes","readinessprobe","no-endpoints"],
  ticket_title="Loyalty service 0/2 Ready — pods Running but never pass readiness",
  summary="Pods are Running and the app works, yet the service has no endpoints and users get errors.",
  body=bug_body(
    "Loyalty balance lookups fail sitewide. The pods are Running — not crashing, not restarting — but the Deployment reports 0/2 Ready and the Service routes nothing.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=loyalty — Running but READY 0/1.",
     "kubectl describe pod <pod> — readiness probe failing with 404. Which path is it checking?",
     "curl the app from inside the pod: which paths actually exist?"],
    "readiness passes on a real endpoint; 2/2 Ready; endpoints populated; HTTP 200 through the service.",
    "Point readiness at an endpoint the app serves, roll out, commit."),
  tags=["kubernetes","readiness"], repo=name, seed=2042,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nServes on / — no /healthz routes in this build.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'path: "/", port: 80')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["Running ≠ Ready. Which gate decides Ready?",
         "describe the pod: readiness returns 404. The probe asks for a path this build doesn't serve.",
         "Align the probe with reality (or ship the endpoint). Commit whichever contract you choose."]))

# 043 — missing required env
name = "invoice"
bad = deploy(name, command='          command: ["/bin/sh", "-c"]\n          args:\n            - |\n              if [ -z "$INVOICE_REGION" ]; then echo "FATAL: INVOICE_REGION not set" >&2; exit 1; fi\n              exec nginx -g \'daemon off;\'\n')
good = bad.replace("          ports: [{ containerPort: 80 }]",
 '          env:\n            - { name: INVOICE_REGION, value: "eu-central" }\n          ports: [{ containerPort: 80 }]')
S.append(dict(sid="043-missing-env", title="Invoice generator down after the config 'simplification'",
  level="intern", minutes=20, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4955", prio="P2", labels=["kubernetes","configuration","crashloopbackoff"],
  ticket_title="Invoice generator crash-looping — refuses to start without region config",
  summary="A cleanup removed 'redundant' env vars. One of them wasn't redundant.",
  body=bug_body(
    "Invoices stopped generating after change #7961 removed 'redundant' environment configuration from the Deployment.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=invoice — CrashLoopBackOff.",
     "kubectl logs <pod> --previous — the app names exactly which setting it refuses to start without.",
     "git log the repo's k8s/app.yaml: what did the cleanup delete?"],
    "pods start with the required region configured; 2/2 Ready; HTTP 200.",
    "Restore the required environment variable with a reviewed value; commit it with a comment marking it REQUIRED."),
  tags=["kubernetes","configuration"], repo=name, seed=2043,
  broken={"manifests/app.yaml": bad + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": bad + "---\n" + svc(name), "README.md": f"# {name}\nRequires INVOICE_REGION at boot (billing jurisdiction).\n"},
  solution={"00-fixed.yaml": good}, repo_fix={"k8s/app.yaml": good + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'INVOICE_REGION')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["The previous logs say precisely what's missing.",
         "The README documents the boot contract. The cleanup broke it.",
         "Restore the env var in the manifest — and mark it required so the next cleanup doesn't repeat this."]))

# 044 — nginx conf syntax error
name = "landing"
badconf = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: landing-nginx
  namespace: default
data:
  default.conf: |
    server {
      listen 80
      location / { return 200 'landing ok'; add_header Content-Type text/plain; }
    }
'''
goodconf = badconf.replace("listen 80\n", "listen 80;\n")
dep = deploy(name, mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
             volumes='      volumes:\n        - name: conf\n          configMap: { name: landing-nginx }\n')
S.append(dict(sid="044-config-syntax", title="Landing page down after a one-line config edit",
  level="intern", minutes=20, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4961", prio="P2", labels=["nginx","configmap","syntax"],
  ticket_title="Landing pods crash on start — config parse failure after hotfix",
  summary="Someone hand-edited the nginx ConfigMap in a hurry. The container has opinions about semicolons.",
  body=bug_body(
    "The landing page went down minutes after a 'trivial' config hotfix (change #7970). Containers exit at startup.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=landing — CrashLoopBackOff.",
     "kubectl logs <pod> --previous — nginx reports the file, line, and reason.",
     "Read the ConfigMap exactly as the container sees it."],
    "nginx parses its config, pods 2/2 Ready, / returns 200.",
    "Fix the config in the repo (the source of truth), re-apply, restart the deployment."),
  tags=["nginx","configmap"], repo=name, seed=2044,
  broken={"manifests/00-conf.yaml": badconf, "manifests/10-app.yaml": dep + "---\n" + svc(name)},
  repo_files={"k8s/conf.yaml": badconf, "k8s/app.yaml": dep + "---\n" + svc(name),
              "README.md": f"# {name}\nnginx config lives in k8s/conf.yaml — edit THERE, not live.\n"},
  solution={"00-conf-fixed.yaml": goodconf,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/landing\nkubectl -n default rollout status deploy/landing --timeout=120s\n"},
  repo_fix={"k8s/conf.yaml": goodconf},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/conf.yaml", r'listen 80;')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["nginx tells you the exact line it choked on — in the previous logs.",
         "One missing character. Fix it in the repo, not just live.",
         "Mounted ConfigMaps don't restart pods: roll the deployment after applying."]))

# 045 — initContainer failure
name = "rewards"
badinit = '''      initContainers:
        - name: warm-cache
          image: alpine:3.21
          command: ["sh", "-c", "wget -q -T 3 -O /dev/null http://cache-warmer.internal.acme/prime && echo ok"]
'''
goodinit = '''      initContainers:
        - name: warm-cache
          image: alpine:3.21
          command: ["sh", "-c", "echo 'cache warm skipped: warmer decommissioned (OPS-4968)'"]
'''
b = deploy(name, init=badinit); g = deploy(name, init=goodinit)
S.append(dict(sid="045-init-blocked", title="Rewards pods stuck in Init forever",
  level="junior", minutes=25, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4968", prio="P2", labels=["kubernetes","initcontainer","dependency"],
  ticket_title="Rewards deployment stuck Init:0/1 — init step waits on a dead dependency",
  summary="Pods never leave Init. The main container is fine; something before it is not.",
  body=bug_body(
    "Rewards has been down since the platform team decommissioned the old cache-warmer host. Pods sit in Init:0/1 (or Init:Error) and the main container never starts.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=rewards — STATUS Init:Error / Init:CrashLoopBackOff.",
     "kubectl logs <pod> -c warm-cache — what is the init step trying to reach?",
     "Ask: does that dependency still exist anywhere?"],
    "pods pass init, reach 2/2 Ready, serve HTTP 200.",
    "Remove or replace the dead init dependency; commit the change with the decommission reference."),
  tags=["kubernetes","initcontainer"], repo=name, seed=2045,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nInit used to prime the (now decommissioned) cache warmer.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'decommissioned')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["The pod status prefix tells you which phase is stuck: Init.",
         "Logs of the INIT container (-c warm-cache), not the app container.",
         "The dependency it waits on was decommissioned. The init step must go — via the repo."]))

# 046 — configmap items key missing
name = "banner"
cm = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: banner-content
  namespace: default
data:
  index.html: "<h1>Acme Winter Sale</h1>"
'''
b = deploy(name, mounts='          volumeMounts:\n            - { name: content, mountPath: /usr/share/nginx/html, readOnly: true }\n',
           volumes='      volumes:\n        - name: content\n          configMap:\n            name: banner-content\n            items:\n              - { key: "index-v2.html", path: "index.html" }\n')
g = b.replace('key: "index-v2.html"', 'key: "index.html"')
S.append(dict(sid="046-mount-key", title="Banner pods stuck ContainerCreating after the content handoff",
  level="junior", minutes=25, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4974", prio="P2", labels=["kubernetes","configmap","volume-mount"],
  ticket_title="Banner pods ContainerCreating forever — volume references a key that doesn't exist",
  summary="Marketing renamed a content key on their side of the handoff. The volume spec didn't get the memo.",
  body=bug_body(
    "The seasonal banner never came up after the content handoff. Pods sit in ContainerCreating indefinitely — no crash, no logs, nothing.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=banner — ContainerCreating, 0 restarts, no logs.",
     "No logs means the container never started: describe the pod and read the mount events.",
     "Compare the volume's items[].key against the keys the ConfigMap actually has."],
    "the volume mounts, pods reach Ready, / serves the banner with HTTP 200.",
    "Align the mount's key reference with the real ConfigMap key; commit the corrected spec."),
  tags=["kubernetes","configmap"], repo=name, seed=2046,
  broken={"manifests/00-content.yaml": cm, "manifests/10-app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "k8s/content.yaml": cm,
              "README.md": f"# {name}\nStatic banner served from the banner-content ConfigMap.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'key: "index.html"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["ContainerCreating with zero logs: the kubelet can't ASSEMBLE the pod. Events say why.",
         "The volume asks the ConfigMap for a specific key. List what keys actually exist.",
         "Fix the items[].key mapping and commit — the handoff doc should get a note too."]))

# 047 — entrypoint typo
name = "webhooks"
b = deploy(name, command='          command: ["ngnix", "-g", "daemon off;"]\n')
g = deploy(name, command='          command: ["nginx", "-g", "daemon off;"]\n')
S.append(dict(sid="047-entrypoint-typo", title="Webhook relay: exit code 127 on every start",
  level="intern", minutes=15, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4980", prio="P2", labels=["kubernetes","container-command","exit-127"],
  ticket_title="Webhook relay CrashLoopBackOff with exit code 127",
  summary="Exit 127. Every operations engineer learns what that number means exactly once.",
  body=bug_body(
    "Partner webhooks are queueing: the relay crash-loops with exit code 127 since last night's 'no-op' manifest refactor.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=webhooks — CrashLoopBackOff.",
     "kubectl describe pod <pod> — Last State: Terminated, Exit Code 127.",
     "127 means 'command not found'. Read the container command VERY carefully."],
    "the container command resolves to a real binary; 2/2 Ready; HTTP 200.",
    "Fix the typo, roll out, commit — and consider a CI schema check that catches this class."),
  tags=["kubernetes","crashloopbackoff"], repo=name, seed=2047,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nPlain nginx relay.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'command: \["nginx"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["Exit code 127 has one meaning. Look it up if you haven't met it.",
         "Read the command array character by character."]))

# 048 — dependency scaled to zero
front = "shopfront"; back = "pricing"
frontconf = f'''apiVersion: v1
kind: ConfigMap
metadata:
  name: shopfront-nginx
  namespace: default
data:
  default.conf: |
    server {{
      listen 80;
      location / {{
        proxy_pass http://pricing.default.svc.cluster.local/;
        proxy_connect_timeout 2s;
      }}
      location /healthz {{ return 200 'ok'; }}
    }}
'''
frontdep = deploy(front, mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                  volumes='      volumes:\n        - name: conf\n          configMap: { name: shopfront-nginx }\n').replace(
                  'httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
backdep0 = deploy(back, replicas=0)
backdep2 = deploy(back, replicas=2)
S.append(dict(sid="048-scaled-to-zero", title="Shopfront 502s — the dependency everyone forgot",
  level="junior", minutes=25, project=("OPS","Operations & Support"), issue_type="Bug",
  key="OPS-4987", prio="P1", labels=["kubernetes","dependency","scale","production-issue"],
  ticket_title="Shopfront 502 on all product pages — pricing dependency has zero replicas",
  summary="During the cost sprint someone scaled 'an unused service' to zero. It was not unused.",
  body=bug_body(
    "Every product page 502s. Shopfront itself is healthy. Last week's cost-reduction sprint scaled several 'unused' services to zero replicas.",
    "Acme Retail primary cluster, namespace default; shopfront → pricing call path.",
    ["curl the shopfront service — 502.",
     "kubectl get deploy — read the READY column for every service on the call path.",
     "One dependency shows 0/0. Zero desired is not an outage k8s will fix for you."],
    "pricing restored to its documented baseline (2 replicas), shopfront serving 200 end to end.",
    "Scale the dependency back, verify end to end, commit the correct replica count, and flag the cost-sprint list for review."),
  tags=["kubernetes","dependency"], repo=front, seed=2048,
  broken={"manifests/00-conf.yaml": frontconf,
          "manifests/05-pricing.yaml": backdep0 + "---\n" + svc(back),
          "manifests/10-shopfront.yaml": frontdep + "---\n" + svc(front)},
  repo_files={"k8s/pricing.yaml": backdep0 + "---\n" + svc(back),
              "k8s/shopfront.yaml": frontdep + "---\n" + svc(front),
              "README.md": "# shopfront\nBaseline: pricing runs 2 replicas minimum (see capacity doc).\n"},
  solution={"00-pricing-fixed.yaml": backdep2},
  repo_fix={"k8s/pricing.yaml": backdep2 + "---\n" + svc(back)},
  probes=[http_probe(front, id="shopfront-http-200"),
          ready_probe(back, id="pricing-ready", assert_expr="status.readyReplicas >= 1"),
          repo_probe(front, "k8s/pricing.yaml", r'replicas: 2', id="shopfront-fix-in-repo")],
  sym=["shopfront-http-200", "pricing-ready"], root=["shopfront-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Shopfront is fine. What does it call?",
         "kubectl get deploy: READY 0/0 is a decision, not a failure — someone made it.",
         "Restore the baseline IN THE REPO; live-only scaling will be 'cost-optimized' again next sprint."]))

# ================================================================ REL (9 new)
P_REL = ("REL", "Release Engineering")

# 103 imagePullPolicy Never
name = "promos"
b = deploy(name, image="acme/promos:2.4.1", extra="          imagePullPolicy: Never\n")
g = deploy(name, image="nginx:1.27-alpine")
S.append(dict(sid="103-pull-policy", title="Promos release: ErrImageNeverPull on every node",
  level="junior", minutes=25, project=P_REL, issue_type="Bug",
  key="REL-4893", prio="P2", labels=["release","imagepullpolicy","kubernetes"],
  ticket_title="Promos rollout failing — ErrImageNeverPull, image not preloaded",
  summary="A build-pipeline assumption ('images are preloaded on nodes') met a cluster where they aren't.",
  body=bug_body(
    "The promos rollout fails on every node with ErrImageNeverPull. The old CI pipeline preloaded images onto nodes; the new cluster doesn't do that.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=promos — ErrImageNeverPull.",
     "kubectl describe pod <pod> — 'Container image ... is not present with pull policy of Never'.",
     "Ask what guarantees the pipeline actually provides on THIS cluster."],
    "images pull normally; 2/2 Ready; HTTP 200.",
    "Fix the pull policy and reference a published image; commit; open a follow-up on the pipeline assumption."),
  tags=["release","kubernetes"], repo=name, seed=2103,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nLegacy note: images preloaded by CI (no longer true).\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'nginx:1\.27-alpine')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["The error names the pull policy explicitly.",
         "Never means never: the kubelet won't even try the registry.",
         "Point at a published image with a sane policy and commit."]))

# 104 stuck rollout (new version never ready)
name = "quotes"
b = deploy(name).replace('httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/ready", port: 80 }')
g = deploy(name)
S.append(dict(sid="104-stuck-rollout", title="Quotes v2 rollout has been 'progressing' for six hours",
  level="junior", minutes=25, project=P_REL, issue_type="Bug",
  key="REL-4907", prio="P1", labels=["release","rollout","readiness","progressdeadline"],
  ticket_title="Quotes deployment stuck — new ReplicaSet never becomes Ready",
  summary="The release train is blocked: the rollout neither completes nor fails loudly.",
  body=bug_body(
    "The quotes v2 rollout started at 08:12 and is still 'progressing'. Release engineering can't ship anything behind it. kubectl rollout status hangs.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl rollout status deploy/quotes — waiting forever.",
     "kubectl get rs -l app=quotes — the new ReplicaSet has pods; are any Ready?",
     "kubectl describe pod on a new pod — why does readiness fail on v2?"],
    "the rollout completes: all replicas of a WORKING version Ready and serving 200.",
    "Either fix v2's readiness contract or roll back — then codify the working spec. A rollout stuck half-done is the worst of both worlds."),
  tags=["release","rollout"], repo=name, seed=2104,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nv2 changed the health contract — allegedly.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'path: "/", port: 80')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["A rollout 'progresses' until every new pod passes readiness. Are they?",
         "The new version probes /ready. Does this build serve it?",
         "Decide like a release engineer: fix forward or roll back — but leave the repo matching reality."]))

# 105 private registry, missing pull secret
name = "checkout-v3"
b = deploy(name, image="registry.internal.acme:5443/payments/checkout:3.0.0",
           extra="          imagePullPolicy: IfNotPresent\n").replace(
  "      containers:", "      imagePullSecrets:\n        - name: internal-registry-cred\n      containers:")
g = deploy(name, image="nginx:1.27-alpine")
S.append(dict(sid="105-pull-secret", title="checkout-v3 pilot can't pull from the internal registry",
  level="junior", minutes=25, project=P_REL, issue_type="Bug",
  key="REL-4915", prio="P2", labels=["release","registry","imagepullsecrets"],
  ticket_title="checkout-v3 ImagePullBackOff — registry credential missing in namespace",
  summary="The pilot references the internal registry, but the pull credential was never provisioned here.",
  body=bug_body(
    "The checkout-v3 pilot deployment can't start: ImagePullBackOff pulling from registry.internal.acme. The referenced pull secret doesn't exist in this namespace — and platform says that registry is being decommissioned anyway.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=checkout-v3 — ImagePullBackOff / ErrImagePull.",
     "kubectl describe pod — read both errors: the pull failure AND the missing secret event.",
     "kubectl get secret internal-registry-cred — does it exist here at all?"],
    "the pilot runs from the supported public mirror; 2/2 Ready; HTTP 200.",
    "Repoint the image to the supported mirror (decommission note REL-4890 applies) and drop the dead secret reference; commit."),
  tags=["release","registry"], repo=name, seed=2105,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nPilot build. Internal registry is being decommissioned — use the mirror.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'nginx:1\.27-alpine')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Two clues in describe: the pull error and a mount/secret event.",
         "Even with the secret, that registry is going away. What's the supported path?",
         "Repoint, clean up the dead reference, commit."]))

# 106 port mismatch
name = "giftcards"
b = deploy(name, port=8080, probes=False) + '''          # NOTE: nginx in this build listens on 80; the manifest says 8080.
'''
b = deploy(name, probes=False).replace("ports: [{ containerPort: 80 }]", "ports: [{ containerPort: 80 }]")
bsvc = svc(name, target=8080)
gsvc = svc(name)
gd = deploy(name)
bd = deploy(name)
S.append(dict(sid="106-port-mismatch", title="Giftcards 'deployed successfully' but nothing connects",
  level="intern", minutes=20, project=P_REL, issue_type="Bug",
  key="REL-4921", prio="P2", labels=["release","service","targetport"],
  ticket_title="Giftcards unreachable post-deploy — service targets a port nothing listens on",
  summary="The deploy went green. The service points at the wrong port. Both things are true.",
  body=bug_body(
    "Release notes say giftcards deployed successfully — pods are Ready. Every request through the service gets connection refused.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=giftcards — Running and Ready (readiness hits the pod directly).",
     "curl the SERVICE — refused. The pod is fine; the path to it isn't.",
     "Compare service targetPort with the container's real listening port."],
    "service targetPort matches the container port; HTTP 200 through the service.",
    "Align the ports, commit, and add 'through-the-service' checks to the release verification."),
  tags=["release","service"], repo=name, seed=2106,
  broken={"manifests/app.yaml": bd + "---\n" + bsvc},
  repo_files={"k8s/app.yaml": bd + "---\n" + bsvc, "README.md": f"# {name}\nnginx listens on 80.\n"},
  solution={"00-svc-fixed.yaml": gsvc},
  repo_fix={"k8s/app.yaml": gd + "---\n" + gsvc},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'targetPort: 80\b')],
  sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["Pods Ready + service refused = the wiring between them.",
         "kubectl get endpoints: present, but pointing at which PORT?",
         "targetPort must match where the process listens."]))

# 107 replicas zero freeze
name = "wishlist"
b = deploy(name, replicas=0); g = deploy(name)
S.append(dict(sid="107-freeze-zero", title="Wishlist never came back after the release freeze",
  level="intern", minutes=15, project=P_REL, issue_type="Task",
  key="REL-4928", prio="P2", labels=["release","scale","freeze"],
  ticket_title="Restore wishlist service after freeze — replicas pinned to zero",
  summary="The freeze ended two days ago. One service missed the memo.",
  body=task_body(
    "Restore the wishlist service to its production baseline after the release-freeze scale-down.",
    "During the payment-provider migration freeze, several tier-3 services were scaled to zero. The freeze lifted Tuesday; wishlist was missed in the restore checklist.",
    ["Confirm current state: deployment exists, replicas pinned to 0.",
     "Restore the documented baseline (2 replicas) and verify Ready + HTTP 200 through the service.",
     "Commit the baseline to the repo so the manifest matches reality.",
     "Add wishlist to the freeze restore checklist (note in README acceptable)."]),
  tags=["release","scale"], repo=name, seed=2107,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nBaseline: 2 replicas.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name, assert_expr="status.readyReplicas >= 2"),
          repo_probe(name, "k8s/app.yaml", r'replicas: 2')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["kubectl get deploy wishlist: desired count says everything.",
         "Scale is a spec, not an incident. Fix the spec — in Git."]))

# 108 paused deployment
name = "receipts"
b = deploy(name, paused="\n  paused: true"); g = deploy(name)
S.append(dict(sid="108-paused", title="Receipts deployment ignores every change",
  level="junior", minutes=20, project=P_REL, issue_type="Bug",
  key="REL-4934", prio="P2", labels=["release","rollout","paused"],
  ticket_title="Receipts rollout inert — deployment paused since the last incident freeze",
  summary="Apply succeeds, nothing happens. The deployment was paused mid-incident and never resumed.",
  body=bug_body(
    "Receipts changes apply cleanly but no pods are ever created or updated — the deployment has been inert since last month's incident. Someone paused the rollout during firefighting and never resumed it.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get deploy receipts — 0 ready, no ReplicaSet activity.",
     "kubectl rollout status deploy/receipts — read what it says about the state.",
     "kubectl get deploy receipts -o yaml | grep -n paused"],
    "the deployment reconciles again: pods created, 2/2 Ready, HTTP 200.",
    "Resume the rollout, verify, and remove the paused flag from the committed spec — a pause is an action, not configuration."),
  tags=["release","rollout"], repo=name, seed=2108,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'spec:\s*\n  replicas: 2')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Applies succeed but the controller does nothing. What tells a Deployment controller to stand down?",
         "grep the live spec for 'paused'.",
         "kubectl rollout resume — then make sure the repo doesn't re-pause it on next apply."]))

# 109 templating leftover
name = "search-v2"
b = deploy(name, image="acme/search:{{ .Values.tag }}")
g = deploy(name, image="nginx:1.27-alpine")
S.append(dict(sid="109-template-leak", title="search-v2: InvalidImageName from a half-rendered template",
  level="junior", minutes=20, project=P_REL, issue_type="Bug",
  key="REL-4940", prio="P2", labels=["release","templating","helm"],
  ticket_title="search-v2 InvalidImageName — unrendered template variable shipped to the cluster",
  summary="Someone applied a template instead of its output. The kubelet does not speak Helm.",
  body=bug_body(
    "search-v2 pods fail instantly with InvalidImageName. The image reference in the live spec contains template syntax — the manifest was applied without rendering.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=search-v2 — InvalidImageName.",
     "kubectl get deploy search-v2 -o jsonpath='{.spec.template.spec.containers[0].image}'",
     "That's not an image reference. Where in the pipeline should rendering have happened?"],
    "a fully-rendered image reference; 2/2 Ready; HTTP 200.",
    "Ship the rendered value, commit it, and add a pipeline gate that rejects '{{' in applied manifests."),
  tags=["release","templating"], repo=name, seed=2109,
  broken={"manifests/app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": b + "---\n" + svc(name), "README.md": f"# {name}\nRendered by CI — supposedly.\n"},
  solution={"00-fixed.yaml": g}, repo_fix={"k8s/app.yaml": g + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'nginx:1\.27-alpine')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["InvalidImageName is a PARSE failure — look at the string itself.",
         "Mustaches in production are a pipeline smell. Fix the value now, the pipeline after."]))

# 110 failed migration job gate
name = "catalog-v2"
badjob = '''apiVersion: batch/v1
kind: Job
metadata:
  name: catalog-migrate
  namespace: default
spec:
  backoffLimit: 2
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: migrate
          image: alpine:3.21
          command: ["sh", "-c", "echo 'applying schema v2'; exit 1  # migration script path wrong: /sql/v2.sql not mounted"]
'''
goodjob = badjob.replace('''command: ["sh", "-c", "echo 'applying schema v2'; exit 1  # migration script path wrong: /sql/v2.sql not mounted"]''',
                         '''command: ["sh", "-c", "echo 'applying schema v2'; touch /tmp/done; echo migrated"]''')
initwait = '''      initContainers:
        - name: wait-migration
          image: alpine:3.21
          command: ["sh", "-c", "until wget -q -T 2 -O /dev/null http://migration-gate.default.svc.cluster.local/ 2>/dev/null; do echo waiting for migration; sleep 3; done"]
'''
# gate service backed by a pod the JOB creates? Simpler honest gate: init waits on job completion via kubectl not available... use: gate = job creates a ConfigMap? needs RBAC. Use plain dependency: app init waits for gate SERVICE that solution deploys after job succeeds.
gatepod = '''apiVersion: v1
kind: Pod
metadata:
  name: migration-gate
  namespace: default
  labels: { app: migration-gate }
spec:
  containers:
    - name: gate
      image: nginx:1.27-alpine
      ports: [{ containerPort: 80 }]
---
apiVersion: v1
kind: Service
metadata:
  name: migration-gate
  namespace: default
spec:
  selector: { app: migration-gate }
  ports: [{ port: 80, targetPort: 80 }]
'''
b = deploy(name, init=initwait)
S.append(dict(sid="110-migration-gate", title="catalog-v2 blocked behind a failed migration",
  level="mid", minutes=35, project=P_REL, issue_type="Bug",
  key="REL-4949", prio="P1", labels=["release","migration","job","gate"],
  ticket_title="catalog-v2 pods waiting on migration gate — migration Job exhausted retries",
  summary="The release gates on a schema migration. The migration failed three times and gave up; the app waits forever.",
  body=bug_body(
    "catalog-v2 pods sit in Init, waiting on the migration gate. The catalog-migrate Job failed and hit its backoffLimit — the gate will never open on its own.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=catalog-v2 — Init:0/1, waiting.",
     "kubectl get jobs — catalog-migrate shows FAILED.",
     "kubectl logs job/catalog-migrate — why did the migration script fail?",
     "Jobs are immutable: you cannot edit a failed Job into passing."],
    "migration completes successfully, the gate opens, catalog-v2 reaches Ready and serves 200.",
    "Fix the migration (delete + re-create the Job with the corrected spec), open the gate, and commit the fixed Job so the next environment doesn't repeat this."),
  tags=["release","migration"], repo=name, seed=2110,
  broken={"manifests/00-migrate-job.yaml": badjob, "manifests/10-app.yaml": b + "---\n" + svc(name)},
  repo_files={"k8s/migrate-job.yaml": badjob, "k8s/app.yaml": b + "---\n" + svc(name),
              "README.md": f"# {name}\nRelease gate: app waits for migration-gate service, deployed once the migration Job succeeds.\n"},
  solution={"00-migrate-fixed.yaml": goodjob, "10-gate.yaml": gatepod},
  repo_fix={"k8s/migrate-job.yaml": goodjob},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/migrate-job.yaml", r'touch /tmp/done')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_MID,
  hints=["The app isn't broken — it's OBEDIENT. What is it waiting for?",
         "The Job already gave up (backoffLimit). Read its logs for the real failure.",
         "Failed Jobs can't be edited. Delete, fix the spec, re-create — and only then open the gate.",
         "Commit the corrected Job; a migration that only works after hand-surgery isn't a release process."]))

# 111 canary crashing
stable = deploy("recsys", labels_extra=", track: stable").replace(
    "matchLabels: { app: recsys }", "matchLabels: { app: recsys, track: stable }")
canary = deploy("recsys-canary", replicas=1, command='          command: ["sh", "-c", "echo canary build segfault simulation >&2; exit 139"]\n',
                probes=False).replace(
                "matchLabels: { app: recsys-canary }", "matchLabels: { app: recsys, track: canary }").replace(
                "labels: { app: recsys-canary }\n    spec:", "labels: { app: recsys, track: canary }\n    spec:")
canary_fixed = canary.replace('          command: ["sh", "-c", "echo canary build segfault simulation >&2; exit 139"]\n', "")
S.append(dict(sid="111-canary-crash", title="Recsys canary is a lawn dart — promotion gate blocked",
  level="mid", minutes=30, project=P_REL, issue_type="Bug",
  key="REL-4958", prio="P1", labels=["release","canary","progressive-delivery"],
  ticket_title="Recsys canary crash-looping — release promotion blocked at 25%",
  summary="Stable serves fine; the canary track dies on arrival. Promotion is frozen until the canary is green or gone.",
  body=bug_body(
    "The recsys canary (track=canary, 1 pod) crash-loops with exit 139. The promotion pipeline is frozen at the canary stage; stable still carries all traffic, but no release can proceed.",
    "Acme Retail primary cluster, namespace default; canary pattern: shared service, track labels.",
    ["kubectl get pods -l app=recsys --show-labels — stable Ready, canary CrashLoopBackOff.",
     "kubectl logs the canary pod --previous — exit 139 is a segfault-class death.",
     "Decide: fix the canary build config, or pull the canary and unblock the train."],
    "canary track Ready (or cleanly withdrawn), promotion unblocked, stable never impacted.",
    "Make the canary healthy (this build's crash flag was a bad launch config — see repo), verify both tracks, commit."),
  tags=["release","canary"], repo="recsys", seed=2111,
  broken={"manifests/00-stable.yaml": stable + "---\n" + svc("recsys"),
          "manifests/10-canary.yaml": canary},
  repo_files={"k8s/stable.yaml": stable + "---\n" + svc("recsys"),
              "k8s/canary.yaml": canary,
              "README.md": "# recsys\nCanary pattern: both tracks share the recsys service via app=recsys.\n"},
  solution={"00-canary-fixed.yaml": canary_fixed},
  repo_fix={"k8s/canary.yaml": canary_fixed},
  probes=[http_probe("recsys"), ready_probe("recsys", id="recsys-stable-ready"),
          ready_probe("recsys-canary", id="recsys-canary-ready"),
          repo_probe("recsys", "k8s/canary.yaml", r'image: nginx:1\.27-alpine\s*\n          ports:', id="recsys-fix-in-repo")],
  sym=["recsys-canary-ready"], root=["recsys-fix-in-repo"], weights=W_BUG_MID,
  hints=["--show-labels separates the tracks. Which one is dying?",
         "Exit 139 = signal 11. This canary never had a chance — look at how it's launched.",
         "Canary discipline: green or gone. Either way, the repo decides."]))

for sc in S:
    emit(sc)
print("part 1 (OPS+REL):", len(S))
