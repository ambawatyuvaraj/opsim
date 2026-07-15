#!/usr/bin/env python3
"""Generate the Phase 5 static-fault scenario catalog (SCENARIO_SPEC §4).
Every scenario: really-broken manifests, seeded repo, solution/ (fixed yaml +
optional repo-fix/ tree for the codified part), probes, hints, README.
Convention consumed by the generic acceptance harness:
  solution/*.yaml            → kubectl-applied in order
  solution/repo-fix/<repo>/  → committed to the seeded repo (repo-check credit)
"""
import os, textwrap, json

import os as _os
ROOT = _os.path.join(_os.path.dirname(_os.path.dirname(_os.path.dirname(_os.path.abspath(__file__)))), "scenarios")

APP_SH = '''          command: ["/bin/sh", "-c"]
          args:
            - |
              echo "{name} starting"
              exec nginx -g 'daemon off;'
'''

def nginx_deploy(name, image="nginx:1.27-alpine", replicas=2, port=80,
                 extra_container="", resources=None, extra_pod="", probes=True,
                 env=""):
    resources = resources or '            requests: { cpu: "25m", memory: "32Mi" }\n            limits: { cpu: "200m", memory: "128Mi" }'
    rp = ""
    if probes:
        rp = f'''          readinessProbe:
            httpGet: {{ path: "/", port: {port} }}
            initialDelaySeconds: 2
            periodSeconds: 5
'''
    return f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: {replicas}
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: {name}
          image: {image}
          ports: [{{ containerPort: {port} }}]
{env}{rp}          resources:
{resources}
{extra_container}{extra_pod}'''

def svc(name, selector=None, port=80, target=80):
    selector = selector or name
    return f'''apiVersion: v1
kind: Service
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  selector: {{ app: {selector} }}
  ports:
    - {{ name: http, port: {port}, targetPort: {target} }}
  type: ClusterIP
'''

def std_probes(name, extra=None, repo=None, repo_file=None, repo_match=None):
    p = [
        {"id": f"{name}-http-200", "kind": "http", "params": {
            "url": f"http://{name}.default.svc.cluster.local/", "expect_status": 200,
            "timeout_s": 4, "retries": 3, "in_cluster": True}},
        {"id": f"{name}-replicas-ready", "kind": "k8s-resource", "params": {
            "group": "apps", "version": "v1", "resource": "deployments",
            "name": name, "namespace": "default",
            "assert": "status.readyReplicas == spec.replicas", "retries": 3, "timeout_s": 8}},
    ]
    if repo:
        p.append({"id": f"{name}-fix-in-repo", "kind": "repo-check", "params": {
            "repo": repo, "file": repo_file, "must_match": repo_match}})
    if extra:
        p.extend(extra)
    return p

def yaml_probes(probes):
    out = []
    for pr in probes:
        params = "\n".join(f"        {k}: {json.dumps(v)}" for k, v in pr["params"].items())
        out.append(f'    - id: "{pr["id"]}"\n      kind: "{pr["kind"]}"\n      params:\n{params}')
    return "\n".join(out)

def write(path, content):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(content)

def scenario_yaml(sid, title, level, minutes, summary, tags, ticket_key, ticket_prio,
                  ticket_title, ticket_body, repo, applies, probes, sym, root,
                  weights, hints, seed, project=("OPS", "Operations & Support"),
                  issue_type="Bug", labels=None):
    hints_yaml = "\n".join(f'  - "{h}"' for h in hints)
    labels_yaml = ", ".join(f'"{l}"' for l in (labels or []))
    tags_yaml = ", ".join(f'"{t}"' for t in tags)
    applies_yaml = "\n".join(f'    - "{a}"' for a in applies)
    sym_yaml = ", ".join(f'"{s}"' for s in sym)
    root_yaml = ", ".join(f'"{r}"' for r in root)
    weights_yaml = "\n".join(f"    {k}: {v}" for k, v in weights.items())
    return f'''apiVersion: opsim.dev/v1
kind: Scenario

metadata:
  id: "{sid}"
  title: "{title}"
  level: {level}
  roles: ["devops", "sre"]
  estimated_minutes: {minutes}
  summary: "{summary}"
  tags: [{tags_yaml}]

company:
  name: "Acme Retail"
  project:
    key: "{project[0]}"
    name: "{project[1]}"
  ticket:
    key: "{ticket_key}"
    priority: "{ticket_prio}"
    issue_type: "{issue_type}"
    title: "{ticket_title}"
    labels: [{labels_yaml}]
    body: |
{textwrap.indent(ticket_body.strip(), "      ")}
    reported_by: "Support"
  comms: []

infra:
  cluster:
    nodes: 1
    k8s_version: "v1.30"
  observability: [prometheus, grafana, loki]
  images: []
  repos:
    - name: "{repo}"
      path: "repo/{repo}"
  apply:
{applies_yaml}

time_model:
  t0: "2025-11-14T14:00:00Z"
  slow_during_incident: true
  seed: {seed}

sim:
  controllers: []
  faults:
    - key: "{sid}-fault"
      injector: "static-manifest"
  consequences: []

incidents:
  - key: "{sid}-incident"
    severity: "{ticket_prio}"
    symptom_probes: [{sym_yaml}]
    root_cause_probes: [{root_yaml}]
    recurrence:
      delay_sim: null

evaluation:
  probes:
{yaml_probes(probes)}
  weights:
{weights_yaml}

hints:
{hints_yaml}
'''

W_INTERN = {"availability": 0.5, "mttr": 0.2, "infra_correctness": 0.2, "automation_quality": 0.1}
W_JUNIOR = {"availability": 0.4, "mttr": 0.2, "infra_correctness": 0.2, "automation_quality": 0.2}
W_SENIOR = {"availability": 0.25, "mttr": 0.1, "error_budget_burn": 0.2,
            "reliability_over_time": 0.15, "infra_correctness": 0.1, "automation_quality": 0.2}

# ---------------------------------------------------------------- scenarios

S = []

# 002 image pull
name = "gallery"
broken = nginx_deploy(name, image="registry.local:5000/acme/gallery:v2-final")
fixed  = nginx_deploy(name, image="nginx:1.27-alpine")
S.append(dict(
    sid="002-image-pull", title="New gallery release won't start", level="intern",
    minutes=20, summary="The product gallery rollout is stuck: new pods never come up.",
    tags=["kubernetes", "imagepullbackoff", "registry"],
    ticket=("REL-4890", "P2", "Gallery v2 rollout stuck — replacement pods never start",
            """Issue: This morning's gallery v2 release (change #7741) never completed. The
rollout replaced the old ReplicaSet but the new pods are not serving traffic.
Release manager is blocking the release train until root cause is confirmed.

Environment: staging-equivalent cluster (Acme Retail primary), namespace default.

Steps to Reproduce / Logs:
1. kubectl get pods -n default — new gallery pods stuck, STATUS is not Running.
2. kubectl describe pod <pod-name> — read the events at the bottom carefully.
3. kubectl rollout history deploy/gallery — compare against the previous revision.

Expected Behavior: `kubectl rollout status deploy/gallery` completes; 2/2 replicas
Ready and serving HTTP 200 on the ClusterIP service.

Immediate Remediation Required: restore gallery to a serving state, then make
sure the repo's k8s/gallery.yaml can never ship this failure mode again — the
next deploy must come from a corrected source of truth."""),
    project=('REL', 'Release Engineering'), issue_type="Bug", labels=['release', 'imagepullbackoff', 'registry', 'kubernetes'],
    repo=name, broken={"manifests/gallery.yaml": broken + "---\n" + svc(name)},
    repo_files={f"k8s/gallery.yaml": broken + "---\n" + svc(name),
                "README.md": f"# {name}\nDeployed from k8s/. Images come from the team registry — check the tag actually exists.\n"},
    solution={"00-fixed.yaml": fixed},
    repo_fix={f"k8s/gallery.yaml": fixed + "---\n" + svc(name)},
    probes=std_probes(name, repo=name, repo_file="k8s/gallery.yaml",
                      repo_match=r"image:\s*nginx:1\.27-alpine"),
    sym=[f"{name}-http-200", f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_INTERN, seed=1002,
    hints=["Are the pods even running? `kubectl get pods` — look at STATUS.",
           "ImagePullBackOff. Describe the pod and read the pull error carefully.",
           "Does that image tag exist anywhere? Compare with what ran before (`kubectl rollout history deploy/gallery`).",
           "Point the Deployment at an image that exists, roll out, and fix the repo so the next deploy doesn't repeat this."]))

# 003 service selector
name = "search"
dep = nginx_deploy(name)
S.append(dict(
    sid="003-service-selector", title="Search returns connection errors", level="intern",
    minutes=20, summary="Search pods look healthy but nothing can reach them.",
    tags=["kubernetes", "service", "selector", "endpoints"],
    ticket=("NET-4901", "P2", "Search API unreachable from storefront after replatform merge",
            """Issue: Storefront calls to the search API fail with connection refused since
the replatform merge landed. The search team insists their pods are healthy —
and they are. Nothing is routing to them.

Environment: Acme Retail primary cluster, namespace default.

Steps to Reproduce / Logs:
1. From any client: curl http://search.default.svc.cluster.local/ → connection refused.
2. kubectl get pods -l app=search — all Running and Ready.
3. kubectl get endpoints search — inspect carefully. A Service with no endpoints
   routes nowhere, regardless of pod health.

Expected Behavior: the search Service selects the search pods; endpoints
populated; storefront requests return HTTP 200.

Immediate Remediation Required: reconnect the Service to its pods, then commit
the corrected manifest so the replatform branch can't reintroduce the drift."""),
    project=('NET', 'Network & Traffic Engineering'), issue_type="Bug", labels=['service-discovery', 'endpoints', 'kubernetes', 'selector'],
    repo=name, broken={"manifests/search.yaml": dep + "---\n" + svc(name, selector="search-api")},
    repo_files={"k8s/search.yaml": dep + "---\n" + svc(name, selector="search-api"),
                "README.md": "# search\nNote: the replatform renamed some labels. Deployed from k8s/.\n"},
    solution={"00-fixed.yaml": svc(name)},
    repo_fix={"k8s/search.yaml": dep + "---\n" + svc(name)},
    probes=std_probes(name, repo=name, repo_file="k8s/search.yaml",
                      repo_match=r"selector:\s*\{\s*app:\s*search\s*\}"),
    sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"],
    weights=W_INTERN, seed=1003,
    hints=["Pods green but connections refused — what sits between a client and a pod?",
           "`kubectl get endpoints search`. Empty? A Service only routes to pods its selector matches.",
           "Compare the Service selector with the pod labels (`kubectl get pods --show-labels`).",
           "Fix the selector, confirm endpoints appear, and commit the corrected manifest."]))

# 004 missing configmap
name = "profile"
env_block = '''          envFrom:
            - configMapRef: { name: profile-config }
'''
dep_broken = nginx_deploy(name, env=env_block)
cm = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: profile-config
  namespace: default
data:
  PROFILE_MODE: "standard"
'''
S.append(dict(
    sid="004-missing-configmap", title="Profile service stuck in ContainerCreating… then erroring", level="intern",
    minutes=20, summary="Profile pods can't start: something they need at boot doesn't exist.",
    tags=["kubernetes", "configmap", "createcontainerconfigerror"],
    ticket=("OPS-4912", "P2", "Profile pages 5xx — pods failing at container create",
            """Issue: Profile pages return 5xx sitewide. Profile pods cycle through
CreateContainerConfigError and never become Ready. Timing correlates with last
night's "cleanup of unused resources" (change #7802).

Environment: Acme Retail primary cluster, namespace default.

Steps to Reproduce / Logs:
1. kubectl get pods -l app=profile — pods present but not Ready.
2. kubectl describe pod <pod-name> — the event log names exactly which
   referenced object cannot be found.
3. Compare what the Deployment consumes (envFrom) against what actually exists
   in the namespace (kubectl get configmaps).

Expected Behavior: profile pods start, pass readiness on /, and serve HTTP 200.

Immediate Remediation Required: restore the missing dependency from the repo
(the repo is the source of truth — the cluster lost it, the repo didn't)."""),
    project=('OPS', 'Operations & Support'), issue_type="Bug", labels=['kubernetes', 'configmap', 'createcontainerconfigerror'],
    repo=name, broken={"manifests/profile.yaml": dep_broken + "---\n" + svc(name)},
    repo_files={"k8s/profile.yaml": dep_broken + "---\n" + svc(name),
                "k8s/configmap.yaml": cm,
                "README.md": "# profile\nBoot-time config comes from the profile-config ConfigMap (k8s/configmap.yaml).\n"},
    solution={"00-configmap.yaml": cm},
    repo_fix={},
    probes=std_probes(name, repo=name, repo_file="k8s/configmap.yaml",
                      repo_match=r"PROFILE_MODE"),
    sym=[f"{name}-http-200", f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_INTERN, seed=1004,
    hints=["What state are the pods in? Describe one and read the events at the bottom.",
           "CreateContainerConfigError: the container references something that doesn't exist in the cluster.",
           "The repo has the resource the cleanup deleted. Compare k8s/ with what's actually in the cluster.",
           "Re-apply the missing resource; the pods recover on their own."]))

# 005 bad liveness
name = "basket"
bad_probe = nginx_deploy(name, probes=False) + '''          livenessProbe:
            httpGet: { path: "/", port: 8081 }
            initialDelaySeconds: 3
            periodSeconds: 5
            failureThreshold: 2
          readinessProbe:
            httpGet: { path: "/", port: 80 }
            initialDelaySeconds: 2
            periodSeconds: 5
'''
# note: build manually below instead
dep_bad = f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: 2
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: {name}
          image: nginx:1.27-alpine
          ports: [{{ containerPort: 80 }}]
          livenessProbe:
            httpGet: {{ path: "/", port: 8081 }}   # wrong port: kills healthy pods
            initialDelaySeconds: 3
            periodSeconds: 5
            failureThreshold: 2
          readinessProbe:
            httpGet: {{ path: "/", port: 80 }}
            initialDelaySeconds: 2
            periodSeconds: 5
          resources:
            requests: {{ cpu: "25m", memory: "32Mi" }}
            limits: {{ cpu: "200m", memory: "128Mi" }}
'''
dep_good = dep_bad.replace('httpGet: { path: "/", port: 8081 }   # wrong port: kills healthy pods',
                           'httpGet: { path: "/", port: 80 }')
S.append(dict(
    sid="005-bad-liveness", title="Basket service restarts every few seconds", level="intern",
    minutes=25, summary="Basket pods serve fine for seconds, then get killed. Again. And again.",
    tags=["kubernetes", "livenessprobe", "restarts"],
    ticket=("OPS-4923", "P1", "Basket service killed every few seconds — restart counts climbing",
            """Issue: Users lose their baskets constantly. Basket pods serve correctly for a
few seconds, then get killed and restarted — the application is NOT crashing;
something is killing healthy containers. Restart counts grow without bound.

Environment: Acme Retail primary cluster, namespace default, service basket:80.

Steps to Reproduce / Logs:
1. kubectl get pods -l app=basket — RESTARTS increments every ~30 seconds.
2. kubectl describe pod <pod-name> — Last State: Terminated; read WHO terminated
   it and WHY in the events (hint: it is the kubelet, acting on configuration).
3. Compare the probe configuration against the port the container actually
   listens on.

Expected Behavior: pods stay Running with zero restarts under normal operation;
2/2 replicas Ready continuously.

Immediate Remediation Required: stop the kill loop, then commit the corrected
probe configuration — this exact YAML is about to be copied to three other
services by the template repo."""),
    project=('OPS', 'Operations & Support'), issue_type="Bug", labels=['kubernetes', 'livenessprobe', 'restart-loop', 'production-issue'],
    repo=name, broken={"manifests/basket.yaml": dep_bad + "---\n" + svc(name)},
    repo_files={"k8s/basket.yaml": dep_bad + "---\n" + svc(name),
                "README.md": "# basket\nServes on :80. Health endpoints on the same port.\n"},
    solution={"00-fixed.yaml": dep_good},
    repo_fix={"k8s/basket.yaml": dep_good + "---\n" + svc(name)},
    probes=std_probes(name, repo=name, repo_file="k8s/basket.yaml",
                      repo_match=r"livenessProbe:[\s\S]{0,60}port:\s*80\b"),
    sym=[f"{name}-http-200", f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_INTERN, seed=1005,
    hints=["Restart count climbs but the app isn't crashing. Who else can kill a container?",
           "Describe a pod: the kubelet is killing it. Read WHY in the events.",
           "Liveness probe failing — against which port does it check, and where does the app actually listen?",
           "Align the probe with reality, roll out, commit."]))

# 006 pending resources
name = "reports"
dep_bad = nginx_deploy(name, replicas=1, resources='            requests: { cpu: "64", memory: "64Gi" }\n            limits: { cpu: "64", memory: "64Gi" }')
dep_good = nginx_deploy(name, replicas=1)
S.append(dict(
    sid="006-pending-resources", title="Reports service never schedules", level="intern",
    minutes=20, summary="The reports pod sits Pending forever after a 'performance tuning' change.",
    tags=["kubernetes", "scheduling", "resources", "pending"],
    ticket=("CAP-4931", "P2", "Reports pod unschedulable after resource 'tuning' — finance blocked",
            """Issue: Finance cannot pull month-end reports. The reports pod has been Pending
for hours and will never schedule. Yesterday a well-meaning change (#7815)
"tuned resource requests for performance".

Environment: Acme Retail primary cluster (single node), namespace default.

Steps to Reproduce / Logs:
1. kubectl get pods -l app=reports — STATUS Pending, 0/1 Ready.
2. kubectl describe pod <pod-name> — the scheduler states the exact reason
   under Events (Insufficient cpu / Insufficient memory).
3. kubectl describe node — compare Allocatable against what the pod requests.

Expected Behavior: reports schedules on the existing node, becomes Ready, and
serves HTTP 200; requests sized to observed usage, not aspiration.

Immediate Remediation Required: right-size requests/limits so the pod fits
real capacity, roll out, and commit the sane values with a comment explaining
the sizing rationale."""),
    project=('CAP', 'Capacity & Performance'), issue_type="Bug", labels=['scheduling', 'resources', 'pending', 'kubernetes'],
    repo=name, broken={"manifests/reports.yaml": dep_bad + "---\n" + svc(name)},
    repo_files={"k8s/reports.yaml": dep_bad + "---\n" + svc(name),
                "README.md": "# reports\nSingle replica reporting UI.\n"},
    solution={"00-fixed.yaml": dep_good},
    repo_fix={"k8s/reports.yaml": dep_good + "---\n" + svc(name)},
    probes=std_probes(name, repo=name, repo_file="k8s/reports.yaml",
                      repo_match=r'cpu:\s*"25m"'),
    sym=[f"{name}-http-200", f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_INTERN, seed=1006,
    hints=["Pending means the scheduler can't place it. Describe the pod — the reason is spelled out.",
           "Insufficient cpu/memory: compare the pod's requests with what the node actually has (`kubectl describe node`).",
           "Right-size the requests, re-apply, and commit the sane values."]))

# 011 pvc pending (junior)
name = "uploads"
pvc_bad = '''apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: uploads-data
  namespace: default
spec:
  storageClassName: fast-ssd
  accessModes: [ReadWriteOnce]
  resources:
    requests: { storage: 1Gi }
'''
pvc_good = pvc_bad.replace("fast-ssd", "standard")
dep = f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: 1
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: {name}
          image: nginx:1.27-alpine
          ports: [{{ containerPort: 80 }}]
          volumeMounts:
            - {{ name: data, mountPath: /data }}
          readinessProbe:
            httpGet: {{ path: "/", port: 80 }}
            initialDelaySeconds: 2
            periodSeconds: 5
          resources:
            requests: {{ cpu: "25m", memory: "32Mi" }}
            limits: {{ cpu: "200m", memory: "128Mi" }}
      volumes:
        - name: data
          persistentVolumeClaim: {{ claimName: uploads-data }}
'''
S.append(dict(
    sid="011-pvc-pending", title="Avatar uploads are down", level="junior",
    minutes=25, summary="Users can't upload avatars. The uploads pod never starts — storage never arrives.",
    tags=["kubernetes", "pvc", "storageclass", "pending"],
    ticket=("DATA-5015", "P2", "Avatar uploads down — volume claim stuck Pending after storage migration",
            """Issue: Users cannot upload avatars. The uploads pod never starts because its
PersistentVolumeClaim has been Pending since the storage migration window.

Environment: Acme Retail primary cluster, namespace default.

Steps to Reproduce / Logs:
1. kubectl get pods -l app=uploads — Pending; events reference an unbound claim.
2. kubectl get pvc uploads-data — STATUS Pending. Describe it: which
   StorageClass does it request?
3. kubectl get storageclass — list what this cluster actually offers post-
   migration.

Expected Behavior: uploads-data binds immediately, pod mounts /data, service
serves HTTP 200.

Immediate Remediation Required: repoint the claim at a StorageClass that
exists (note: most PVC fields are immutable — recreate, don't patch), verify
the bind, and commit the corrected claim so fresh environments provision
correctly."""),
    project=('DATA', 'Data Platform'), issue_type="Bug", labels=['storage', 'pvc', 'storageclass', 'kubernetes'],
    repo=name, broken={"manifests/00-pvc.yaml": pvc_bad, "manifests/10-uploads.yaml": dep + "---\n" + svc(name)},
    repo_files={"k8s/pvc.yaml": pvc_bad, "k8s/uploads.yaml": dep + "---\n" + svc(name),
                "README.md": "# uploads\nAvatar upload service. Persists to the uploads-data PVC.\n"},
    solution={"00-pvc-fixed.yaml": pvc_good},
    repo_fix={"k8s/pvc.yaml": pvc_good},
    probes=std_probes(name, repo=name, repo_file="k8s/pvc.yaml",
                      repo_match=r"storageClassName:\s*standard"),
    sym=[f"{name}-http-200", f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_JUNIOR, seed=1011,
    hints=["The pod is Pending. Its events point at a claim. Check `kubectl get pvc`.",
           "The PVC is Pending too — which StorageClass does it ask for, and which exist (`kubectl get storageclass`)?",
           "The migration renamed the class. Point the claim at one that exists. PVCs are immutable-ish: delete and re-create it.",
           "Commit the corrected claim so the next environment doesn't hit this."]))

# 012 wrong upstream dns (junior)
name = "storefront"
cm_bad = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: storefront-nginx
  namespace: default
data:
  default.conf: |
    server {
      listen 80;
      location / {
        proxy_pass http://catalog-svc.default.svc.cluster.local/;
        proxy_connect_timeout 2s;
        proxy_read_timeout 3s;
      }
      location /healthz { return 200 'ok'; }
    }
'''
cm_good = cm_bad.replace("catalog-svc.default", "catalog.default")
catalog = nginx_deploy("catalog") + "---\n" + svc("catalog")
front = f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: 2
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: {name}
          image: nginx:1.27-alpine
          ports: [{{ containerPort: 80 }}]
          volumeMounts:
            - {{ name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }}
          readinessProbe:
            httpGet: {{ path: "/healthz", port: 80 }}
            initialDelaySeconds: 2
            periodSeconds: 5
          resources:
            requests: {{ cpu: "25m", memory: "32Mi" }}
            limits: {{ cpu: "200m", memory: "128Mi" }}
      volumes:
        - name: conf
          configMap: {{ name: storefront-nginx }}
'''
S.append(dict(
    sid="012-wrong-upstream", title="Storefront 502s on every page", level="junior",
    minutes=25, summary="The storefront proxies to a backend that 'does not exist'. It worked before the rename.",
    tags=["kubernetes", "dns", "nginx", "502"],
    ticket=("NET-5022", "P1", "Storefront 502 Bad Gateway sitewide — upstream name does not resolve",
            """Issue: Every storefront page returns 502 since the catalog team "simplified"
their service names. The catalog service itself is up and healthy — the
storefront proxy cannot find it.

Environment: Acme Retail primary cluster; storefront (nginx) → catalog upstream.

Steps to Reproduce / Logs:
1. curl http://storefront.default.svc.cluster.local/ → 502 Bad Gateway.
2. kubectl exec into a storefront pod; curl the proxy_pass target from
   k8s/conf.yaml directly — name resolution fails.
3. kubectl get svc — what is the catalog service actually called now?

Expected Behavior: storefront proxies to the live catalog service and returns
HTTP 200 end to end.

Immediate Remediation Required: correct the upstream in the nginx ConfigMap,
restart the deployment (mounted ConfigMaps do not hot-reload into nginx), and
commit the fix. Coordinate a naming contract with the catalog team afterward."""),
    project=('NET', 'Network & Traffic Engineering'), issue_type="Bug", labels=['nginx', 'dns', '502', 'service-naming'],
    repo=name,
    broken={"manifests/00-catalog.yaml": catalog, "manifests/05-conf.yaml": cm_bad,
            "manifests/10-storefront.yaml": front + "---\n" + svc(name)},
    repo_files={"k8s/conf.yaml": cm_bad, "k8s/storefront.yaml": front + "---\n" + svc(name),
                "README.md": "# storefront\nnginx front proxying the catalog backend (see k8s/conf.yaml).\n"},
    solution={"00-conf-fixed.yaml": cm_good,
              "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/storefront\nkubectl -n default rollout status deploy/storefront --timeout=120s\n"},
    repo_fix={"k8s/conf.yaml": cm_good},
    probes=[{"id": f"{name}-http-200", "kind": "http", "params": {
                "url": f"http://{name}.default.svc.cluster.local/", "expect_status": 200,
                "timeout_s": 6, "retries": 3, "in_cluster": True}},
            {"id": f"{name}-replicas-ready", "kind": "k8s-resource", "params": {
                "group": "apps", "version": "v1", "resource": "deployments",
                "name": name, "namespace": "default",
                "assert": "status.readyReplicas == spec.replicas", "retries": 3, "timeout_s": 8}},
            {"id": f"{name}-fix-in-repo", "kind": "repo-check", "params": {
                "repo": name, "file": "k8s/conf.yaml",
                "must_match": r"proxy_pass http://catalog\.default"}}],
    sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"],
    weights=W_JUNIOR, seed=1012,
    hints=["502 means the proxy reached nginx but nginx couldn't reach its upstream.",
           "Exec into a storefront pod and try the upstream yourself: `curl -v` the proxy_pass target.",
           "Name resolution fails. What is the catalog service actually called now (`kubectl get svc`)?",
           "Fix the upstream in the ConfigMap, restart the deployment (mounted configs don't hot-reload), commit."]))

# 013 secret missing key (junior)
name = "billing"
secret = '''apiVersion: v1
kind: Secret
metadata:
  name: billing-keys
  namespace: default
type: Opaque
stringData:
  API_KEY: "sk-synthetic-not-real"
'''
dep_bad = f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: 1
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: {name}
          image: nginx:1.27-alpine
          ports: [{{ containerPort: 80 }}]
          env:
            - name: BILLING_API_KEY
              valueFrom:
                secretKeyRef:
                  name: billing-keys
                  key: BILLING_API_KEY    # key doesn't exist: pod can't start
          readinessProbe:
            httpGet: {{ path: "/", port: 80 }}
            initialDelaySeconds: 2
            periodSeconds: 5
          resources:
            requests: {{ cpu: "25m", memory: "32Mi" }}
            limits: {{ cpu: "200m", memory: "128Mi" }}
'''
dep_good = dep_bad.replace("key: BILLING_API_KEY    # key doesn't exist: pod can't start", "key: API_KEY")
S.append(dict(
    sid="013-secret-key", title="Billing worker won't boot after credential rotation", level="junior",
    minutes=25, summary="Billing pods error at container-create. The secret was 'rotated' last night.",
    tags=["kubernetes", "secret", "createcontainerconfigerror"],
    ticket=("SEC-5031", "P1", "Billing halted after credential rotation — pods failing at start",
            """Issue: Billing stopped processing at 03:20 UTC, immediately after the
scheduled quarterly credential rotation. Pods fail with
CreateContainerConfigError and the payment queue is backing up.

Environment: Acme Retail primary cluster, namespace default; secret billing-keys.

Steps to Reproduce / Logs:
1. kubectl get pods -l app=billing — CreateContainerConfigError.
2. kubectl describe pod <pod-name> — the error names the exact secret key the
   container demands.
3. kubectl get secret billing-keys -o yaml — compare the keys that exist
   against the key the Deployment references. The rotation renamed something.

Expected Behavior: billing pods start, mount their credential, serve HTTP 200,
and process the queue.

Immediate Remediation Required: align the Deployment's secretKeyRef with the
rotated secret (or restore the agreed key name), commit the fix, and flag the
rotation runbook so the key-name contract is explicit next quarter."""),
    project=('SEC', 'Security Operations'), issue_type="Bug", labels=['secrets-management', 'rotation', 'createcontainerconfigerror'],
    repo=name, broken={"manifests/00-secret.yaml": secret, "manifests/10-billing.yaml": dep_bad + "---\n" + svc(name)},
    repo_files={"k8s/billing.yaml": dep_bad + "---\n" + svc(name),
                "README.md": "# billing\nReads its API key from the billing-keys Secret.\n"},
    solution={"00-fixed.yaml": dep_good},
    repo_fix={"k8s/billing.yaml": dep_good + "---\n" + svc(name)},
    probes=std_probes(name, repo=name, repo_file="k8s/billing.yaml",
                      repo_match=r"key:\s*API_KEY\b"),
    sym=[f"{name}-http-200", f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_JUNIOR, seed=1013,
    hints=["Describe the pod. The error names exactly what's missing.",
           "Compare the env's secretKeyRef with the keys the Secret actually has (`kubectl get secret billing-keys -o yaml`).",
           "The rotation renamed the key. Point the Deployment at the right one — or agree on the contract and fix the secret. Commit either way."]))

# 021 quota exhausted (mid)
name = "exports"
quota = '''apiVersion: v1
kind: ResourceQuota
metadata:
  name: default-quota
  namespace: default
spec:
  hard:
    pods: "2"
'''
dep3 = nginx_deploy(name, replicas=3)
S.append(dict(
    sid="021-quota-exhausted", title="Exports can't scale for month-end", level="mid",
    minutes=30, summary="Exports needs 3 replicas for month-end. Two of them will never appear.",
    tags=["kubernetes", "resourcequota", "capacity"],
    ticket=("CAP-5121", "P2", "Raise namespace pod quota so exports reaches month-end capacity",
            """Objective: exports must run 3 replicas through the month-end close window
(starts tomorrow 00:00 UTC). It is currently pinned below required capacity by
a platform guardrail applied last week.

Context: the platform team rolled out ResourceQuotas to every namespace
(change #7830). The default namespace quota was sized before month-end
requirements were gathered.

Technical Requirements:
- Diagnose why the exports ReplicaSet cannot reach 3/3 (kubectl describe
  replicaset — the create-denial names the gate).
- Raise the namespace quota DELIBERATELY: size it for month-end plus headroom,
  do not simply delete the guardrail.
- Confirm 3/3 Ready and the service serving HTTP 200.
- Land the new quota value in the platform repo (platform/quota.yaml) with the
  sizing rationale in the commit message."""),
    project=('CAP', 'Capacity & Performance'), issue_type="Task", labels=['resourcequota', 'capacity-planning', 'month-end'],
    repo=name, broken={"manifests/00-quota.yaml": quota, "manifests/10-exports.yaml": dep3 + "---\n" + svc(name)},
    repo_files={"k8s/exports.yaml": dep3 + "---\n" + svc(name),
                "platform/quota.yaml": quota,
                "README.md": "# exports\nMonth-end batch export UI. Requires 3 replicas during close.\n"},
    solution={"00-quota-fixed.yaml": quota.replace('pods: "2"', 'pods: "10"')},
    repo_fix={"platform/quota.yaml": quota.replace('pods: "2"', 'pods: "10"')},
    probes=std_probes(name, repo=name, repo_file="platform/quota.yaml",
                      repo_match=r'pods:\s*"10"'),
    sym=[f"{name}-replicas-ready"], root=[f"{name}-fix-in-repo"],
    weights=W_JUNIOR, seed=1021,
    hints=["3 desired, fewer exist, pods aren't Pending — they're absent. Who refuses to CREATE pods?",
           "`kubectl describe replicaset` for exports: the error names the gate.",
           "A ResourceQuota caps pods in this namespace — and other things run here too.",
           "Raise the quota deliberately (and put the change in the platform repo), don't just delete the guardrail."]))

# 030 senior: upstream auth cascade
gw_cm_bad = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: gateway-nginx
  namespace: default
data:
  default.conf: |
    server {
      listen 80;
      location / {
        proxy_pass http://inventory.default.svc.cluster.local/;
        proxy_set_header X-Internal-Token "tok-old-rotated-away";
        proxy_connect_timeout 2s;
      }
      location /healthz { return 200 'ok'; }
    }
'''
gw_cm_good = gw_cm_bad.replace("tok-old-rotated-away", "tok-2025-q4-current")
inv_cm = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: inventory-nginx
  namespace: default
data:
  default.conf: |
    server {
      listen 80;
      set $expected "tok-2025-q4-current";
      location / {
        if ($http_x_internal_token != $expected) { return 403; }
        return 200 'inventory ok';
      }
      location /healthz { return 200 'ok'; }
    }
'''
def conf_nginx(name, cmname):
    return f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: 1
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: {name}
          image: nginx:1.27-alpine
          ports: [{{ containerPort: 80 }}]
          volumeMounts:
            - {{ name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }}
          readinessProbe:
            httpGet: {{ path: "/healthz", port: 80 }}
            initialDelaySeconds: 2
            periodSeconds: 5
          resources:
            requests: {{ cpu: "25m", memory: "32Mi" }}
            limits: {{ cpu: "200m", memory: "128Mi" }}
      volumes:
        - name: conf
          configMap: {{ name: {cmname} }}
'''
S.append(dict(
    sid="030-token-cascade", title="Third-party sellers report intermittent 403s", level="senior",
    minutes=45, summary="Sellers get 403s from the partner gateway. Both services involved say they're healthy. Nobody changed 'anything'.",
    tags=["kubernetes", "auth", "rotation", "multi-service"],
    ticket=("SEC-5301", "P1", "Partner gateway rejecting sellers with 403 — suspected rotation fallout",
            """Issue: Third-party sellers receive intermittent-then-constant 403 Forbidden
from the partner gateway. Revenue-impacting. Gateway team says "we just proxy";
inventory team says "we're healthy". Security completed a service-token
rotation program last week.

Environment: Acme Retail primary cluster; gateway → inventory internal call
path secured by an X-Internal-Token header.

Steps to Reproduce / Logs:
1. curl http://gateway.default.svc.cluster.local/ → 403.
2. curl inventory directly from inside the cluster WITHOUT the header → 403;
   with the CURRENT token → 200. Whose 403 is the partner actually seeing?
3. Read the gateway's nginx config (k8s/gw-conf.yaml): which token does it
   still present?

Expected Behavior: gateway forwards partner calls with the current internal
token; inventory returns 200; sellers unblocked.

Immediate Remediation Required: align the gateway's token with the rotated
value, restart the gateway, codify in the repo, and file a gap against the
rotation program — it updated the enforcer but not the caller."""),
    project=('SEC', 'Security Operations'), issue_type="Incident", labels=['auth', 'token-rotation', 'multi-service', 'production-issue'],
    repo="gateway",
    broken={"manifests/00-inv-conf.yaml": inv_cm,
            "manifests/05-inventory.yaml": conf_nginx("inventory", "inventory-nginx") + "---\n" + svc("inventory"),
            "manifests/10-gw-conf.yaml": gw_cm_bad,
            "manifests/15-gateway.yaml": conf_nginx("gateway", "gateway-nginx") + "---\n" + svc("gateway")},
    repo_files={"k8s/gw-conf.yaml": gw_cm_bad,
                "k8s/gateway.yaml": conf_nginx("gateway", "gateway-nginx") + "---\n" + svc("gateway"),
                "RUNBOOK.md": "# partner gateway\nProxies partner calls into inventory with an internal service token.\nTokens are managed by the security rotation program (quarterly).\n"},
    solution={"00-gw-conf-fixed.yaml": gw_cm_good,
              "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/gateway\nkubectl -n default rollout status deploy/gateway --timeout=120s\n"},
    repo_fix={"k8s/gw-conf.yaml": gw_cm_good},
    probes=[{"id": "gateway-200", "kind": "http", "params": {
                "url": "http://gateway.default.svc.cluster.local/", "expect_status": 200,
                "timeout_s": 6, "retries": 3, "in_cluster": True}},
            {"id": "gateway-ready", "kind": "k8s-resource", "params": {
                "group": "apps", "version": "v1", "resource": "deployments",
                "name": "gateway", "namespace": "default",
                "assert": "status.readyReplicas == spec.replicas", "retries": 3, "timeout_s": 8}},
            {"id": "gateway-fix-in-repo", "kind": "repo-check", "params": {
                "repo": "gateway", "file": "k8s/gw-conf.yaml",
                "must_match": r"tok-2025-q4-current"}}],
    sym=["gateway-200"], root=["gateway-fix-in-repo"],
    weights=W_SENIOR, seed=1030,
    hints=["Reproduce first: curl the gateway path a partner uses. Whose status code is that, really?",
           "Trace the hop: curl inventory directly from inside the cluster — with and without the header the gateway sends.",
           "Inventory enforces an internal token. Which token does the gateway present, and which does inventory expect?",
           "The rotation program updated one side. Align the gateway's token, restart it, and codify in the repo."]))

# 040 staff: incident storm
storm_a_cm = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: checkoutv2-config
  namespace: default
data:
  MODE: "production"
'''
storm_a = f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkoutv2
  namespace: default
  labels: {{ app: checkoutv2 }}
spec:
  replicas: 2
  selector:
    matchLabels: {{ app: checkoutv2 }}
  template:
    metadata:
      labels: {{ app: checkoutv2 }}
    spec:
      containers:
        - name: checkoutv2
          image: nginx:1.27-alpine
          command: ["/bin/sh", "-c"]
          args:
            - |
              if [ -z "$MODE" ]; then echo "FATAL: MODE empty" >&2; exit 1; fi
              exec nginx -g 'daemon off;'
          env:
            - name: MODE
              valueFrom:
                configMapKeyRef: {{ name: checkoutv2-config, key: mode, optional: true }}
          ports: [{{ containerPort: 80 }}]
          readinessProbe:
            httpGet: {{ path: "/", port: 80 }}
            initialDelaySeconds: 2
            periodSeconds: 5
          resources:
            requests: {{ cpu: "25m", memory: "32Mi" }}
            limits: {{ cpu: "200m", memory: "128Mi" }}
'''
storm_a_fixed = storm_a.replace("key: mode, optional: true", "key: MODE, optional: true")
S.append(dict(
    sid="040-incident-storm", title="Black Friday eve: everything is on fire", level="staff",
    minutes=60, summary="Two unrelated production fires at once, a tight SLO, and an exec asking for minute-by-minute updates. Triage, fix, keep the budget.",
    tags=["kubernetes", "triage", "multi-fault", "slo"],
    ticket=("OPS-5401", "P1", "SEV1 bridge: checkout-v2 crashlooping AND recommendations 502 — Black Friday eve",
            """Issue: Two simultaneous production failures the night before Black Friday.
A SEV1 bridge is open and an exec is asking for minute-by-minute updates.

  FIRE 1 — checkout-v2 pods are in CrashLoopBackOff since the 21:40 deploy.
  FIRE 2 — the recommendations strip 502s on every page since roughly the same
           window. Recs pods report healthy.

Environment: production cluster (Acme Retail primary), namespace default.
Traffic doubles at 00:00. Quarterly error budget is nearly exhausted — every
minute of checkout downtime is money.

Steps to Reproduce / Logs:
1. Triage first: which fire burns revenue faster? Work that one.
2. checkout-v2: kubectl logs --previous — a startup check is failing on
   configuration. Compare the env reference against the ConfigMap keys.
3. recs: pods Ready but kubectl get endpoints recs is empty — the Service
   selects nothing.

Expected Behavior: both services serving HTTP 200 with all replicas Ready
before the traffic doubles; both fixes committed to the platform repo, not
just hot-patched.

Immediate Remediation Required: restore both paths, watch the error-budget
dimension on the outcome vector, and keep the fixes in version control — the
post-incident review WILL check."""),
    project=('OPS', 'Operations & Support'), issue_type="Incident", labels=['sev1', 'multi-fault', 'triage', 'black-friday', 'production-issue'],
    repo="platform",
    broken={"manifests/00-cm.yaml": storm_a_cm,
            "manifests/05-checkoutv2.yaml": storm_a + "---\n" + svc("checkoutv2"),
            "manifests/10-recs.yaml": nginx_deploy("recs") + "---\n" + svc("recs", selector="recs-v2")},
    repo_files={"k8s/checkoutv2.yaml": storm_a + "---\n" + svc("checkoutv2"),
                "k8s/recs.yaml": nginx_deploy("recs") + "---\n" + svc("recs", selector="recs-v2"),
                "RUNBOOK.md": "# platform\nBlack Friday readiness: checkout-v2 and recommendations are tier-1.\nSLO 99% monthly on both; budget is nearly consumed this quarter.\n"},
    solution={"00-checkoutv2-fixed.yaml": storm_a_fixed,
              "10-recs-svc-fixed.yaml": svc("recs")},
    repo_fix={"k8s/checkoutv2.yaml": storm_a_fixed + "---\n" + svc("checkoutv2"),
              "k8s/recs.yaml": nginx_deploy("recs") + "---\n" + svc("recs")},
    probes=[{"id": "checkoutv2-200", "kind": "http", "params": {
                "url": "http://checkoutv2.default.svc.cluster.local/", "expect_status": 200,
                "timeout_s": 4, "retries": 3, "in_cluster": True}},
            {"id": "checkoutv2-ready", "kind": "k8s-resource", "params": {
                "group": "apps", "version": "v1", "resource": "deployments",
                "name": "checkoutv2", "namespace": "default",
                "assert": "status.readyReplicas == spec.replicas", "retries": 3, "timeout_s": 8}},
            {"id": "recs-200", "kind": "http", "params": {
                "url": "http://recs.default.svc.cluster.local/", "expect_status": 200,
                "timeout_s": 4, "retries": 3, "in_cluster": True}},
            {"id": "storm-fixes-in-repo", "kind": "repo-check", "params": {
                "repo": "platform", "file": "k8s/checkoutv2.yaml",
                "must_match": r"key:\s*MODE\b"}},
            {"id": "storm-recs-in-repo", "kind": "repo-check", "params": {
                "repo": "platform", "file": "k8s/recs.yaml",
                "must_match": r"selector:\s*\{\s*app:\s*recs\s*\}"}}],
    sym=["checkoutv2-200", "checkoutv2-ready", "recs-200"],
    root=["storm-fixes-in-repo", "storm-recs-in-repo"],
    weights={"availability": 0.2, "mttr": 0.1, "error_budget_burn": 0.25,
             "reliability_over_time": 0.15, "infra_correctness": 0.1, "automation_quality": 0.2},
    seed=1040,
    hints=["Two fires. Which one burns revenue faster? Triage before typing.",
           "Checkout-v2: read the previous logs — a startup check is failing on config.",
           "Recommendations: pods fine, service dead. Check the endpoints object.",
           "Both fixes are one-liners — the staff-level part is fixing them IN THE REPO under pressure without breaking anything else.",
           "Watch the outcome vector: the budget dimension is the one the exec sees."]))

# ---------------------------------------------------------------- writer

for sc in S:
    d = os.path.join(ROOT, sc["sid"])
    tk = sc["ticket"]
    applies = sorted(sc["broken"].keys())
    write(os.path.join(d, "scenario.yaml"), scenario_yaml(
        sc["sid"], sc["title"], sc["level"], sc["minutes"], sc["summary"], sc["tags"],
        tk[0], tk[1], tk[2], tk[3], sc["repo"], applies, sc["probes"],
        sc["sym"], sc["root"], sc["weights"], sc["hints"], sc["seed"],
        project=sc.get("project", ("OPS", "Operations & Support")),
        issue_type=sc.get("issue_type", "Bug"),
        labels=sc.get("labels", [])))
    for rel, content in sc["broken"].items():
        write(os.path.join(d, rel), content)
    for rel, content in sc["repo_files"].items():
        write(os.path.join(d, "repo", sc["repo"], rel), content)
    for rel, content in sc["solution"].items():
        p = os.path.join(d, "solution", rel)
        write(p, content)
        if rel.endswith(".sh"):
            os.chmod(p, 0o755)
    for rel, content in sc["repo_fix"].items():
        write(os.path.join(d, "solution", "repo-fix", sc["repo"], rel), content)
    write(os.path.join(d, "README.md"),
          f"# {sc['sid']} — {sc['title']} ({sc['level']})\n\n{sc['summary']}\n\n"
          "Static-fault scenario (SCENARIO_SPEC §4). Solution convention: "
          "`solution/*.yaml` applied in order, `solution/*.sh` executed, "
          "`solution/repo-fix/<repo>/` committed to the seeded repo.\n")
    print("wrote", sc["sid"])
print("total:", len(S))
