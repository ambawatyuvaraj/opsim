#!/usr/bin/env python3
"""Catalog wave 2 part 2 — NET + CAP scenarios. Reuses part 1's helpers."""
import importlib.util, os as _os, os, sys
spec = importlib.util.spec_from_file_location("g1",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "lib.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
deploy, svc, http_probe, ready_probe, repo_probe = g.deploy, g.svc, g.http_probe, g.ready_probe, g.repo_probe
bug_body, task_body, emit = g.bug_body, g.task_body, g.emit
W_BUG_INTERN, W_BUG_JUNIOR, W_BUG_MID, W_SENIOR = g.W_BUG_INTERN, g.W_BUG_JUNIOR, g.W_BUG_MID, g.W_SENIOR

S = []
P_NET = ("NET", "Network & Traffic Engineering")
P_CAP = ("CAP", "Capacity & Performance")

# ================================================================ NET (8 new)

# 203 — targetPort by NAME mismatch
name = "reviews"
bd = deploy(name).replace("ports: [{ containerPort: 80 }]", 'ports: [{ name: web, containerPort: 80 }]')
bsvc = svc(name).replace("targetPort: 80", 'targetPort: "http"').replace("targetPort: 80,", 'targetPort: "http",')
gsvc = svc(name).replace("targetPort: 80", 'targetPort: "web"')
S.append(dict(sid="203-port-name", title="Reviews API dead after the 'ports cleanup' PR",
  level="junior", minutes=25, project=P_NET, issue_type="Bug",
  key="NET-4909", prio="P2", labels=["service","named-ports","endpoints"],
  ticket_title="Reviews service refuses connections — targetPort name matches nothing",
  summary="A cleanup standardized port names in one file and not the other. Named ports must actually match.",
  body=bug_body(
    "The reviews API refuses all connections through its Service since PR #7995 ('standardize port names'). Pods are Ready.",
    "Acme Retail primary cluster, namespace default.",
    ["curl http://reviews.default.svc.cluster.local/ — connection refused.",
     "kubectl get endpoints reviews — present? Look at the PORTS column: empty or wrong.",
     "The Service targets a NAMED port. Compare that name with the container port's name."],
    "service targetPort name matches the container port name; HTTP 200 through the service.",
    "Align the names (one contract, both files), verify endpoints carry a port, commit."),
  tags=["service","kubernetes"], repo=name, seed=2203,
  broken={"manifests/app.yaml": bd + "---\n" + bsvc},
  repo_files={"k8s/app.yaml": bd + "---\n" + bsvc, "README.md": f"# {name}\nContainer port is named 'web'.\n"},
  solution={"00-svc-fixed.yaml": gsvc},
  repo_fix={"k8s/app.yaml": bd + "---\n" + gsvc},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'targetPort: "web"')],
  sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Named targetPorts resolve against container port NAMES, not numbers.",
         "kubectl get endpoints: no ports resolved means the name lookup failed.",
         "Pick one name and use it on both sides."]))

# 204 — ExternalName to a dead host
name = "inventory-view"
proxyconf = f'''apiVersion: v1
kind: ConfigMap
metadata:
  name: inventory-view-nginx
  namespace: default
data:
  default.conf: |
    server {{
      listen 80;
      location / {{
        proxy_pass http://stock.default.svc.cluster.local/;
        proxy_connect_timeout 2s;
        proxy_read_timeout 3s;
      }}
      location /healthz {{ return 200 'ok'; }}
    }}
'''
extname = '''apiVersion: v1
kind: Service
metadata:
  name: stock
  namespace: default
spec:
  type: ExternalName
  externalName: stock-legacy.dc1.acme.corp
'''
stockdep = deploy("stock-api")
goodsvc = svc("stock", selector="stock-api")
viewdep = deploy(name, mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
                 volumes='      volumes:\n        - name: conf\n          configMap: { name: inventory-view-nginx }\n').replace(
                 'httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
S.append(dict(sid="204-externalname", title="Inventory view broken since the datacenter migration 'completed'",
  level="mid", minutes=30, project=P_NET, issue_type="Bug",
  key="NET-4917", prio="P1", labels=["service","externalname","migration-debt"],
  ticket_title="Inventory view 502 — stock service still aliased to the decommissioned DC",
  summary="The migration moved the workload in; nobody moved the Service. It still CNAMEs a dead datacenter host.",
  body=bug_body(
    "Inventory views 502 on every request. The stock workload was migrated INTO this cluster months ago — but its Service is still an ExternalName alias to the old datacenter hostname, which was powered off Friday.",
    "Acme Retail primary cluster, namespace default.",
    ["curl inventory-view — 502.",
     "kubectl get svc stock -o yaml — look at TYPE and externalName. That host is gone.",
     "kubectl get pods -l app=stock-api — the real workload is HERE, unselected."],
    "the stock Service selects the in-cluster workload; inventory-view serves 200 end to end.",
    "Replace the ExternalName alias with a selector Service (delete+recreate — type changes don't patch cleanly), verify, commit, and close out the migration checklist item."),
  tags=["service","migration"], repo=name, seed=2204,
  broken={"manifests/00-conf.yaml": proxyconf, "manifests/05-stock-api.yaml": stockdep,
          "manifests/07-stock-alias.yaml": extname,
          "manifests/10-view.yaml": viewdep + "---\n" + svc(name)},
  repo_files={"k8s/stock-svc.yaml": extname, "k8s/view.yaml": viewdep + "---\n" + svc(name),
              "README.md": f"# {name}\nMigration note: stock alias to DC1 pending cleanup (TICKET: NET-4917).\n"},
  solution={"00-stock-svc-fixed.yaml": goodsvc},
  repo_fix={"k8s/stock-svc.yaml": goodsvc},
  probes=[http_probe(name), ready_probe("stock-api", id="stock-ready"),
          repo_probe(name, "k8s/stock-svc.yaml", r'selector: \{ app: stock-api \}')],
  sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_BUG_MID,
  hints=["The upstream name resolves — to WHAT? dig it from a pod.",
         "ExternalName is a CNAME in Service clothing. The target died with DC1.",
         "The workload already lives here. Give the Service a selector and bury the alias."]))

# 205 — CoreDNS stub zone to blackhole
name = "partsfinder"
corednsbad = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: coredns
  namespace: kube-system
data:
  Corefile: |
    .:53 {
        errors
        health {
           lameduck 5s
        }
        ready
        kubernetes cluster.local in-addr.arpa ip6.arpa {
           pods insecure
           fallthrough in-addr.arpa ip6.arpa
           ttl 30
        }
        prometheus :9153
        forward . /etc/resolv.conf {
           max_concurrent 1000
        }
        cache 30
        loop
        reload
        loadbalance
    }
    acme.internal:53 {
        errors
        forward . 10.255.255.1
    }
'''
corednsgood = corednsbad.replace('''    acme.internal:53 {
        errors
        forward . 10.255.255.1
    }
''','''    acme.internal:53 {
        errors
        rewrite name suppliers.acme.internal suppliers.default.svc.cluster.local
        kubernetes cluster.local in-addr.arpa ip6.arpa {
           pods insecure
           fallthrough
        }
        forward . /etc/resolv.conf
    }
''')
pfconf = f'''apiVersion: v1
kind: ConfigMap
metadata:
  name: partsfinder-nginx
  namespace: default
data:
  default.conf: |
    server {{
      listen 80;
      location / {{
        resolver 10.96.0.10 valid=5s;
        set $upstream http://suppliers.acme.internal;
        proxy_pass $upstream;
        proxy_connect_timeout 2s;
        proxy_read_timeout 3s;
      }}
      location /healthz {{ return 200 'ok'; }}
    }}
'''
suppliers = deploy("suppliers") + "---\n" + svc("suppliers")
pfdep = deploy(name, mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
               volumes='      volumes:\n        - name: conf\n          configMap: { name: partsfinder-nginx }\n').replace(
               'httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
S.append(dict(sid="205-dns-stub", title="Partsfinder times out — only for *.acme.internal names",
  level="senior", minutes=40, project=P_NET, issue_type="Incident",
  key="NET-4926", prio="P1", labels=["coredns","dns","stub-zone","production-issue"],
  ticket_title="Selective DNS blackhole: acme.internal zone forwards to a dead resolver",
  summary="Everything resolves except one private zone. The cluster's DNS has a stub route pointing into the void.",
  body=bug_body(
    "Partsfinder requests hang then 504. Cluster DNS works — kubernetes names, external names, all fine — EXCEPT *.acme.internal, which times out. That zone was stub-routed to a resolver that no longer exists.",
    "Acme Retail primary cluster; CoreDNS in kube-system; app resolves suppliers.acme.internal.",
    ["From the probe/app pod: getent hosts suppliers.acme.internal — hangs/fails.",
     "getent hosts suppliers.default.svc.cluster.local — instant. So DNS itself is alive.",
     "kubectl -n kube-system get cm coredns -o yaml — read the extra server block. Where does that zone forward?"],
    "acme.internal names resolve (rewritten onto the in-cluster service); partsfinder serves 200.",
    "Fix the CoreDNS zone block (rewrite the legacy name onto the cluster service), restart CoreDNS, verify resolution and the app path, commit the Corefile to the repo."),
  tags=["dns","coredns"], repo=name, seed=2205,
  broken={"manifests/00-coredns.yaml": corednsbad, "manifests/05-suppliers.yaml": suppliers,
          "manifests/06-conf.yaml": pfconf, "manifests/10-app.yaml": pfdep + "---\n" + svc(name)},
  repo_files={"k8s/coredns.yaml": corednsbad, "k8s/app.yaml": pfdep + "---\n" + svc(name),
              "README.md": f"# {name}\nLegacy naming: clients call suppliers.acme.internal (contract frozen).\n"},
  solution={"00-coredns-fixed.yaml": corednsgood,
            "99-restart.sh": "#!/bin/sh\nkubectl -n kube-system rollout restart deploy/coredns\nkubectl -n kube-system rollout status deploy/coredns --timeout=120s\nsleep 5\n"},
  repo_fix={"k8s/coredns.yaml": corednsgood},
  probes=[{"id": f"{name}-dns", "kind": "dns", "params": {"host": "suppliers.acme.internal", "timeout_s": 6, "retries": 2}},
          http_probe(name, timeout=6),
          repo_probe(name, "k8s/coredns.yaml", r'rewrite name suppliers\.acme\.internal')],
  sym=[f"{name}-dns", f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_SENIOR,
  hints=["Bisect DNS: cluster.local names vs the failing zone. Which layer differs?",
         "CoreDNS config can carry per-zone server blocks. Read the whole Corefile.",
         "The zone forwards to a resolver that died. Rewrite the legacy name onto the real service.",
         "CoreDNS reloads config, but a rollout restart is faster and certain. Then commit the Corefile."]))

# 206 — label overlap: rogue 500-server joins the service
good6 = deploy("compare")
rogue = deploy("compare-exp", replicas=1, labels_extra="").replace(
  "matchLabels: { app: compare-exp }", "matchLabels: { app: compare-exp }").replace(
  "labels: { app: compare-exp }\n    spec:", "labels: { app: compare-exp }\n    spec:")
# rogue pods must carry app=compare label to join the service, and serve 500
rogueconf = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: compare-exp-nginx
  namespace: default
data:
  default.conf: |
    server {
      listen 80;
      location / { return 500 'experiment: not implemented'; }
    }
'''
roguedep = deploy("compare-exp", replicas=1,
  mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
  volumes='      volumes:\n        - name: conf\n          configMap: { name: compare-exp-nginx }\n',
  probes=False).replace("labels: { app: compare-exp }\n    spec:", "labels: { app: compare-exp, app.kubernetes.io/twin: compare }\n    spec:")
# put the overlapping label in pod template:
roguedep = roguedep.replace("labels: { app: compare-exp, app.kubernetes.io/twin: compare }", "labels: { app: compare, variant: exp }")
roguedep = roguedep.replace("matchLabels: { app: compare-exp }", "matchLabels: { app: compare, variant: exp }")
roguedep_fixed_gone = ""  # solution deletes it
cleanup206 = '''#!/bin/sh
kubectl -n default delete deploy compare-exp --ignore-not-found
kubectl -n default delete cm compare-exp-nginx --ignore-not-found
'''
S.append(dict(sid="206-label-overlap", title="One in three compare requests fails — pods all 'healthy'",
  level="mid", minutes=30, project=P_NET, issue_type="Bug",
  key="NET-4933", prio="P1", labels=["service","selectors","label-hygiene"],
  ticket_title="Intermittent 500s on compare — an experiment's pods joined the production Service",
  summary="A growth experiment reused the production app label. Its pods answer 500 — and the Service happily routes to them.",
  body=bug_body(
    "Compare fails roughly one request in three with a 500 that says 'experiment: not implemented'. Production pods are healthy. A growth-team experiment deployed pods that REUSED the app=compare label — the production Service selects them too.",
    "Acme Retail primary cluster, namespace default.",
    ["curl the compare service repeatedly — intermittent 500 with an experiment banner.",
     "kubectl get pods -l app=compare --show-labels — count them. More than production should have?",
     "kubectl get endpoints compare — every one of those pods is in rotation."],
    "only production pods behind the Service; 6/6 consecutive requests return 200.",
    "Evict the experiment from the production selector (remove the deployment; the experiment must run under its own labels), verify steady 200s, commit the removal."),
  tags=["service","selectors"], repo="compare", seed=2206,
  broken={"manifests/00-app.yaml": good6 + "---\n" + svc("compare"),
          "manifests/05-exp-conf.yaml": rogueconf, "manifests/10-exp.yaml": roguedep},
  repo_files={"k8s/app.yaml": good6 + "---\n" + svc("compare"),
              "k8s/experiment.yaml": roguedep,
              "README.md": "# compare\nLabel contract: app=compare belongs to PRODUCTION only.\n"},
  solution={"00-cleanup.sh": cleanup206},
  repo_fix={"k8s/experiment.yaml": "# removed per NET-4933: experiments may not reuse production labels\n"},
  probes=[{"id": "compare-steady", "kind": "exec", "params": {
            "target": "", "namespace": "opsim-system", "pod": "opsim-probe",
            "command": "n=0; for i in 1 2 3 4 5 6; do c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 http://compare.default.svc.cluster.local/); [ \"$c\" = \"200\" ] && n=$((n+1)); done; [ $n -eq 6 ]",
            "timeout_s": 30, "retries": 2}},
          ready_probe("compare"),
          repo_probe("compare", "k8s/experiment.yaml", r'removed per NET-4933')],
  sym=["compare-steady"], root=["compare-fix-in-repo"], weights=W_BUG_MID,
  hints=["Intermittent by request, not by time: that's round-robin across a bad member.",
         "--show-labels on everything wearing app=compare. Who's an impostor?",
         "Selectors are a contract. Remove the squatter and write the rule down."]))

# 207 — UDP protocol on a TCP service
name = "tracking"
bsvc = svc(name, proto="UDP")
gsvc = svc(name)
dep7 = deploy(name)
S.append(dict(sid="207-udp-proto", title="Tracking API unreachable — copy-paste from the metrics service",
  level="intern", minutes=20, project=P_NET, issue_type="Bug",
  key="NET-4940", prio="P2", labels=["service","protocol","copy-paste"],
  ticket_title="Tracking service connection refused — Service port declared UDP for an HTTP app",
  summary="The Service was copy-pasted from a statsd config. HTTP does not ride UDP.",
  body=bug_body(
    "The shipment tracking API refuses TCP connections through its Service. The Service manifest was copied from the statsd collector and kept protocol: UDP.",
    "Acme Retail primary cluster, namespace default.",
    ["curl tracking.default.svc.cluster.local — refused/timeout.",
     "kubectl get svc tracking -o yaml — check spec.ports[].protocol.",
     "The app speaks HTTP over TCP. The Service forwards UDP datagrams to it."],
    "protocol TCP; HTTP 200 through the service.",
    "Fix the protocol, verify, commit — and stop copy-pasting Service specs across protocol families."),
  tags=["service","protocol"], repo=name, seed=2207,
  broken={"manifests/app.yaml": dep7 + "---\n" + bsvc},
  repo_files={"k8s/app.yaml": dep7 + "---\n" + bsvc, "README.md": f"# {name}\nHTTP API (TCP).\n"},
  solution={"00-svc-fixed.yaml": gsvc},
  repo_fix={"k8s/app.yaml": dep7 + "---\n" + gsvc},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/app.yaml", r'protocol: TCP')],
  sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["Pods fine, service dead: inspect the Service PORT spec, all of it.",
         "One field never survives a copy-paste from statsd."]))

# 208 — app bound to 127.0.0.1
name = "vouchers"
bindconf_bad = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: vouchers-nginx
  namespace: default
data:
  default.conf: |
    server {
      listen 127.0.0.1:80;
      location / { return 200 'vouchers ok'; add_header Content-Type text/plain; }
    }
'''
bindconf_good = bindconf_bad.replace("listen 127.0.0.1:80;", "listen 80;")
dep8 = deploy(name, mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
              volumes='      volumes:\n        - name: conf\n          configMap: { name: vouchers-nginx }\n')
S.append(dict(sid="208-bind-loopback", title="Vouchers works in the container, nowhere else",
  level="junior", minutes=25, project=P_NET, issue_type="Bug",
  key="NET-4948", prio="P2", labels=["bind-address","loopback","readiness"],
  ticket_title="Vouchers never Ready — process listening on loopback only",
  summary="'But it works when I exec in and curl localhost!' Yes. That is exactly the bug.",
  body=bug_body(
    "Vouchers pods run but never pass readiness; the service has no endpoints. The developer insists it works — they exec in and curl 127.0.0.1 successfully.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=vouchers — Running, READY 0/1.",
     "kubectl exec into a pod: curl 127.0.0.1 → 200. curl the POD IP from another pod → refused.",
     "The kubelet probes the pod IP, not loopback. What address does the process bind?"],
    "process binds 0.0.0.0 (all interfaces); readiness passes; HTTP 200 via the service.",
    "Fix the listen address in the repo config, restart the deployment, commit."),
  tags=["networking","bind"], repo=name, seed=2208,
  broken={"manifests/00-conf.yaml": bindconf_bad, "manifests/10-app.yaml": dep8 + "---\n" + svc(name)},
  repo_files={"k8s/conf.yaml": bindconf_bad, "k8s/app.yaml": dep8 + "---\n" + svc(name),
              "README.md": f"# {name}\n"},
  solution={"00-conf-fixed.yaml": bindconf_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/vouchers\nkubectl -n default rollout status deploy/vouchers --timeout=120s\n"},
  repo_fix={"k8s/conf.yaml": bindconf_good},
  probes=[http_probe(name), ready_probe(name), repo_probe(name, "k8s/conf.yaml", r'listen 80;')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Works on localhost, refused on the pod IP: that's a bind address, every time.",
         "The kubelet and the Service both arrive via the pod IP.",
         "listen on all interfaces; restart to pick up the mounted config."]))

# 209 — deployed to the wrong namespace
name = "returns"
shopns = '''apiVersion: v1
kind: Namespace
metadata:
  name: shop
'''
dep9_wrongns = deploy(name, namespace="shop")
dep9_right = deploy(name)
cleanup209 = '''#!/bin/sh
kubectl -n shop delete deploy returns --ignore-not-found
'''
S.append(dict(sid="209-wrong-namespace", title="Returns service 'deployed' — into the wrong namespace",
  level="junior", minutes=25, project=P_NET, issue_type="Bug",
  key="NET-4955", prio="P2", labels=["namespace","endpoints","refactor"],
  ticket_title="Returns endpoints empty — workload landed in 'shop', Service lives in 'default'",
  summary="The namespace refactor moved the Deployment and not the Service. Selectors don't cross namespaces.",
  body=bug_body(
    "Returns is down. The pipeline says deployed (and it did deploy — into the new 'shop' namespace from the half-finished refactor). The Service, DNS name, and every consumer still live in 'default'.",
    "Acme Retail primary cluster; namespaces default + shop.",
    ["kubectl get endpoints returns -n default — empty.",
     "kubectl get pods -A -l app=returns — there they are, one namespace over.",
     "Services select pods in THEIR OWN namespace only."],
    "workload and Service co-located in default; endpoints populated; HTTP 200.",
    "Move the workload back beside its Service (the refactor isn't ready), remove the stray copy, commit — and put a namespace check in the pipeline."),
  tags=["namespace","kubernetes"], repo=name, seed=2209,
  broken={"manifests/00-ns.yaml": shopns, "manifests/05-app-wrongns.yaml": dep9_wrongns,
          "manifests/10-svc.yaml": svc(name)},
  repo_files={"k8s/app.yaml": dep9_wrongns, "k8s/svc.yaml": svc(name),
              "README.md": f"# {name}\nNamespace refactor status: NOT complete — consumers pinned to default.\n"},
  solution={"00-cleanup.sh": cleanup209, "10-app-fixed.yaml": dep9_right},
  repo_fix={"k8s/app.yaml": dep9_right},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "k8s/app.yaml", r'namespace: default')],
  sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Empty endpoints with healthy pods: where exactly are those pods?",
         "kubectl get pods -A. Namespaces are hard walls for selectors.",
         "Re-unite the pair in default; delete the stray; commit."]))

# 210 — proxy upstream wrong PORT
name = "storelocator"
geo = deploy("geo", port=80) + "---\n" + svc("geo")
slconf_bad = f'''apiVersion: v1
kind: ConfigMap
metadata:
  name: storelocator-nginx
  namespace: default
data:
  default.conf: |
    server {{
      listen 80;
      location / {{
        proxy_pass http://geo.default.svc.cluster.local:8443/;
        proxy_connect_timeout 2s;
      }}
      location /healthz {{ return 200 'ok'; }}
    }}
'''
slconf_good = slconf_bad.replace("geo.default.svc.cluster.local:8443", "geo.default.svc.cluster.local:80")
sldep = deploy(name, mounts='          volumeMounts:\n            - { name: conf, mountPath: /etc/nginx/conf.d, readOnly: true }\n',
               volumes='      volumes:\n        - name: conf\n          configMap: { name: storelocator-nginx }\n').replace(
               'httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/healthz", port: 80 }')
S.append(dict(sid="210-upstream-port", title="Store locator 502 — someone 'knew' geo runs on 8443",
  level="intern", minutes=20, project=P_NET, issue_type="Bug",
  key="NET-4961", prio="P2", labels=["proxy","upstream","port"],
  ticket_title="Store locator 502 — proxy targets a port geo never exposed",
  summary="The upstream hostname is right. The port is folklore.",
  body=bug_body(
    "Store locator 502s on every request since its config was 'aligned with the security standard' (https ports everywhere). geo has never listened on 8443.",
    "Acme Retail primary cluster, namespace default.",
    ["curl storelocator — 502.",
     "kubectl get svc geo — which port does the Service actually expose?",
     "From a pod: curl geo.default.svc.cluster.local:80/ works; :8443 refuses."],
    "proxy targets the port geo exposes; 200 end to end.",
    "Fix the upstream port in the repo config, restart, commit."),
  tags=["proxy","networking"], repo=name, seed=2210,
  broken={"manifests/00-geo.yaml": geo, "manifests/05-conf.yaml": slconf_bad,
          "manifests/10-app.yaml": sldep + "---\n" + svc(name)},
  repo_files={"k8s/conf.yaml": slconf_bad, "k8s/app.yaml": sldep + "---\n" + svc(name),
              "README.md": f"# {name}\nUpstream: the geo service (see kubectl get svc geo for the real port).\n"},
  solution={"00-conf-fixed.yaml": slconf_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/storelocator\nkubectl -n default rollout status deploy/storelocator --timeout=120s\n"},
  repo_fix={"k8s/conf.yaml": slconf_good},
  probes=[http_probe(name, timeout=6), ready_probe(name),
          repo_probe(name, "k8s/conf.yaml", r'geo\.default\.svc\.cluster\.local:80')],
  sym=[f"{name}-http-200"], root=[f"{name}-fix-in-repo"], weights=W_BUG_INTERN,
  hints=["502 = upstream unreachable. Test the upstream target yourself, port included.",
         "kubectl get svc geo answers the only question that matters here."]))

# ================================================================ CAP (8 new)

# 301 — LimitRange absurd default
name = "estimator"
lr_bad = '''apiVersion: v1
kind: LimitRange
metadata:
  name: default-limits
  namespace: default
spec:
  limits:
    - type: Container
      defaultRequest: { cpu: "8", memory: "8Gi" }
      default: { cpu: "8", memory: "8Gi" }
'''
lr_good = lr_bad.replace('defaultRequest: { cpu: "8", memory: "8Gi" }', 'defaultRequest: { cpu: "50m", memory: "64Mi" }').replace(
                         'default: { cpu: "8", memory: "8Gi" }', 'default: { cpu: "500m", memory: "256Mi" }')
dep301 = deploy(name, resources="")  # no explicit resources → LimitRange defaults apply
dep301 = deploy(name).replace('''          resources:
            requests: { cpu: "25m", memory: "32Mi" }
            limits: { cpu: "200m", memory: "128Mi" }
''', "")
S.append(dict(sid="301-limitrange", title="Estimator pods unschedulable after the 'defaults' rollout",
  level="mid", minutes=30, project=P_CAP, issue_type="Bug",
  key="CAP-4939", prio="P2", labels=["limitrange","scheduling","defaults"],
  ticket_title="Estimator Pending — namespace LimitRange defaults exceed any node",
  summary="A well-intentioned LimitRange gives every container 8 CPUs by default. The node disagrees.",
  body=bug_body(
    "Estimator pods have been Pending since the platform team shipped namespace 'sane defaults'. The app declares no resources — so it inherits the LimitRange defaults: 8 CPU / 8Gi per container.",
    "Acme Retail primary cluster (single node), namespace default.",
    ["kubectl get pods -l app=estimator — Pending.",
     "kubectl describe pod — Insufficient cpu. But the app never asked for CPU… did it?",
     "kubectl get limitrange -n default -o yaml — read what 'defaults' means here.",
     "kubectl get pod <p> -o jsonpath='{.spec.containers[0].resources}' — the defaults were injected."],
    "LimitRange defaults sized for the fleet; estimator schedules and serves 200.",
    "Right-size the LimitRange (defaults are for safety, not fantasy), re-roll the workload, commit the corrected policy to the platform repo."),
  tags=["limitrange","capacity"], repo=name, seed=2301,
  broken={"manifests/00-limitrange.yaml": lr_bad, "manifests/10-app.yaml": dep301 + "---\n" + svc(name)},
  repo_files={"platform/limitrange.yaml": lr_bad, "k8s/app.yaml": dep301 + "---\n" + svc(name),
              "README.md": f"# {name}\nPlatform policy lives in platform/.\n"},
  solution={"00-lr-fixed.yaml": lr_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/estimator\nkubectl -n default rollout status deploy/estimator --timeout=120s\n"},
  repo_fix={"platform/limitrange.yaml": lr_good},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "platform/limitrange.yaml", r'cpu: "50m"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_MID,
  hints=["The pod requests resources nobody wrote. Where do injected defaults come from?",
         "kubectl get limitrange. Policy objects act at admission — invisible in your YAML.",
         "Fix the policy, then restart the workload so admission runs again."]))

# 302 — quota demands requests
name = "notifier"
q302 = '''apiVersion: v1
kind: ResourceQuota
metadata:
  name: compute-quota
  namespace: default
spec:
  hard:
    requests.cpu: "2"
    requests.memory: 2Gi
'''
dep302_bad = deploy(name).replace('''          resources:
            requests: { cpu: "25m", memory: "32Mi" }
            limits: { cpu: "200m", memory: "128Mi" }
''', "")
dep302_good = deploy(name)
S.append(dict(sid="302-quota-requests", title="Notifier: zero pods, zero errors in the app, zero clues (at first)",
  level="mid", minutes=30, project=P_CAP, issue_type="Bug",
  key="CAP-4946", prio="P1", labels=["resourcequota","requests","admission"],
  ticket_title="Notifier ReplicaSet can't create pods — quota rejects unbudgeted workloads",
  summary="Once a namespace has a compute quota, every pod must declare requests. Notifier declares nothing.",
  body=bug_body(
    "Notifier shows desired 2, current 0 — and no pods at all, not even Pending. The namespace got a compute ResourceQuota last night; quota'd namespaces REJECT pods that don't declare resource requests.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get deploy notifier — 0/2, no pods exist.",
     "kubectl describe rs -l app=notifier — FailedCreate: 'must specify requests.cpu'.",
     "The controller is being refused at admission, quietly, forever."],
    "notifier declares honest requests, schedules, 2/2 Ready, HTTP 200.",
    "Add sized requests/limits to the workload (this is the correct fix — do NOT delete the quota), commit."),
  tags=["resourcequota","capacity"], repo=name, seed=2302,
  broken={"manifests/00-quota.yaml": q302, "manifests/10-app.yaml": dep302_bad + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": dep302_bad + "---\n" + svc(name), "platform/quota.yaml": q302,
              "README.md": f"# {name}\nNamespace has a compute quota: all workloads must declare requests.\n"},
  solution={"00-fixed.yaml": dep302_good},
  repo_fix={"k8s/app.yaml": dep302_good + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "k8s/app.yaml", r'requests: \{ cpu: "25m"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_MID,
  hints=["No pods AT ALL is different from Pending pods. Who creates pods for a Deployment?",
         "describe the ReplicaSet: the API server is refusing creation. Read the message.",
         "The quota is right; the workload is freeloading. Budget it."]))

# 303 — memory quota overcommit
name = "renderer"
q303 = '''apiVersion: v1
kind: ResourceQuota
metadata:
  name: memory-budget
  namespace: default
spec:
  hard:
    requests.memory: 256Mi
'''
dep303_bad = deploy(name, replicas=4).replace('requests: { cpu: "25m", memory: "32Mi" }', 'requests: { cpu: "25m", memory: "128Mi" }')
dep303_good = deploy(name, replicas=2).replace('requests: { cpu: "25m", memory: "32Mi" }', 'requests: { cpu: "25m", memory: "96Mi" }')
S.append(dict(sid="303-mem-budget", title="Renderer scaled to 4, running at 2 — the memory budget says no",
  level="mid", minutes=30, project=P_CAP, issue_type="Task",
  key="CAP-4952", prio="P2", labels=["resourcequota","memory","right-sizing"],
  ticket_title="Fit renderer inside the namespace memory budget without losing capacity",
  summary="4 replicas × 128Mi requested against a 256Mi budget. Two pods will never exist. Do the arithmetic, then the engineering.",
  body=task_body(
    "Make renderer fully scheduled within the namespace's 256Mi request budget, keeping at least 2 serving replicas.",
    "The memory budget (requests.memory: 256Mi) is a hard org decision — finance-backed, not negotiable this quarter. Renderer requests 128Mi per pod and wants 4 pods. Observed usage per pod is ~60Mi.",
    ["Confirm the failure: 2 of 4 pods unschedulable (quota exhausted) — describe the ReplicaSet.",
     "Right-size per-pod requests to observed usage (~60-96Mi) and/or adjust replica count.",
     "End state: ALL desired replicas Ready inside the budget; service serving 200.",
     "Commit the sized workload. Include your arithmetic in the commit message."]),
  tags=["capacity","right-sizing"], repo=name, seed=2303,
  broken={"manifests/00-quota.yaml": q303, "manifests/10-app.yaml": dep303_bad + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": dep303_bad + "---\n" + svc(name), "platform/quota.yaml": q303,
              "README.md": f"# {name}\nObserved steady-state memory per pod: ~60Mi (see dashboards).\n"},
  solution={"00-fixed.yaml": dep303_good},
  repo_fix={"k8s/app.yaml": dep303_good + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "k8s/app.yaml", r'memory: "96Mi"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_MID,
  hints=["requests × replicas ≤ budget. Which side of that inequality do you control?",
         "Requests should track OBSERVED usage plus headroom — not hopes.",
         "readyReplicas == spec.replicas is the bar; pick spec honestly."]))

# 304 — startup OOM (limit below baseline)
name = "thumbnails"
app304 = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: thumbnails-app
  namespace: default
data:
  app.py: |
    import http.server
    # image pipeline warms a ~48MiB decode buffer at boot — by design
    WARM = bytearray(48 * 1024 * 1024)
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            body = b"thumbnails ok\\n"
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        def log_message(self, *a): pass
    http.server.ThreadingHTTPServer(("", 8080), H).serve_forever()
'''
dep304_bad = deploy(name, image="python:3.12-alpine", port=8080,
  command='          command: ["python", "/app/app.py"]\n',
  mounts='          volumeMounts: [{ name: app, mountPath: /app }]\n',
  volumes='      volumes:\n        - name: app\n          configMap: { name: thumbnails-app }\n').replace(
  'limits: { cpu: "200m", memory: "128Mi" }', 'limits: { cpu: "200m", memory: "48Mi" }').replace(
  'httpGet: { path: "/", port: 8080 }', 'httpGet: { path: "/", port: 8080 }')
dep304_good = dep304_bad.replace('limits: { cpu: "200m", memory: "48Mi" }', 'limits: { cpu: "200m", memory: "160Mi" }')
S.append(dict(sid="304-startup-oom", title="Thumbnails OOMKilled at boot, every single time",
  level="junior", minutes=25, project=P_CAP, issue_type="Bug",
  key="CAP-4958", prio="P1", labels=["oomkilled","limits","sizing"],
  ticket_title="Thumbnails crash-loops — memory limit below the app's boot footprint",
  summary="Not a leak: the app legitimately needs more at boot than its limit allows. Kernel wins, always.",
  body=bug_body(
    "Thumbnails crash-loops with OOMKilled on EVERY start — not after hours (that would be a leak) but within seconds. The image pipeline warms a ~48Mi decode buffer at boot by design; the container limit is 48Mi total.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=thumbnails — CrashLoopBackOff, fast.",
     "kubectl describe pod — Last State: OOMKilled. Instant, deterministic.",
     "Read the app source in the repo: the boot allocation is documented and intentional."],
    "limit sized for boot footprint + headroom; pods Ready; HTTP 200; zero OOM restarts.",
    "Size the limit from the documented footprint (interpreter + 48Mi buffer + headroom), roll out, commit with the sizing note."),
  tags=["oom","capacity"], repo=name, seed=2304,
  broken={"manifests/00-app-cm.yaml": app304, "manifests/10-app.yaml": dep304_bad + "---\n" + svc(name, target=8080)},
  repo_files={"k8s/app.yaml": dep304_bad + "---\n" + svc(name, target=8080), "app.py.md": "See ConfigMap: 48MiB warm buffer at boot, by design.\n",
              "README.md": f"# {name}\nBoot warms a 48Mi buffer (intentional).\n"},
  solution={"00-fixed.yaml": dep304_good},
  repo_fix={"k8s/app.yaml": dep304_good + "---\n" + svc(name, target=8080)},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "k8s/app.yaml", r'memory: "160Mi"')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["OOM instantly and deterministically = footprint problem, not leak.",
         "The repo documents the boot buffer. Limits must clear it — interpreter included.",
         "Distinguish this from 'Orders keep dying' (that one drifts). Different diseases, different cures."]))

# 305 — stray debug pod eats the pod quota
name = "exports-v2"
q305 = '''apiVersion: v1
kind: ResourceQuota
metadata:
  name: pod-cap
  namespace: default
spec:
  hard:
    pods: "3"
'''
stray = '''apiVersion: v1
kind: Pod
metadata:
  name: debug-shell-leftover
  namespace: default
  labels: { owner: unknown }
spec:
  containers:
    - name: shell
      image: alpine:3.21
      command: ["sleep", "infinity"]
'''
dep305 = deploy(name, replicas=3)
cleanup305 = '''#!/bin/sh
kubectl -n default delete pod debug-shell-leftover --ignore-not-found
'''
S.append(dict(sid="305-stray-pod", title="exports-v2 stuck at 2/3 — something is squatting the quota",
  level="junior", minutes=25, project=P_CAP, issue_type="Bug",
  key="CAP-4965", prio="P2", labels=["resourcequota","hygiene","debug-pod"],
  ticket_title="exports-v2 missing a replica — leftover debug pod consumes the namespace pod quota",
  summary="Someone's forgotten debug shell has been 'temporarily' running for three weeks. The quota noticed.",
  body=bug_body(
    "exports-v2 runs 2 of 3 desired replicas. The namespace pod quota is 3 — and a leftover debug pod nobody owns has been squatting one slot since the incident three weeks ago.",
    "Acme Retail primary cluster, namespace default (pods quota: 3).",
    ["kubectl get deploy exports-v2 — 2/3.",
     "kubectl describe rs -l app=exports-v2 — FailedCreate: exceeded quota (pods).",
     "kubectl get pods -n default — who is using the third slot? Check ages and owners."],
    "all 3 replicas Ready; only owned, accounted workloads in the namespace.",
    "Remove the orphan, confirm 3/3, and record the removal (repo note) — then propose a TTL policy for debug pods."),
  tags=["resourcequota","hygiene"], repo=name, seed=2305,
  broken={"manifests/00-quota.yaml": q305, "manifests/05-stray.yaml": stray,
          "manifests/10-app.yaml": dep305 + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": dep305 + "---\n" + svc(name), "OPSNOTES.md": "# ops notes\n",
              "README.md": f"# {name}\nQuota: 3 pods in this namespace. All three are ours.\n"},
  solution={"00-cleanup.sh": cleanup305,
            "10-kick.sh": "#!/bin/sh\n# after freeing the quota slot the RS sits in retry backoff; deleting it makes\n# the Deployment create a FRESH RS immediately (no backoff, no surge past quota)\nkubectl -n default delete rs -l app=exports-v2\nkubectl -n default rollout status deploy/exports-v2 --timeout=180s\n"},
  repo_fix={"OPSNOTES.md": "# ops notes\n2025-11-14: removed orphan pod debug-shell-leftover (CAP-4965); proposing debug-pod TTL policy.\n"},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "OPSNOTES.md", r'debug-shell-leftover', id=f"{name}-fix-in-repo")],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["The quota counts PODS, not deployments. All pods.",
         "Sort by age. Three weeks is not 'temporary'.",
         "Delete it, verify 3/3, and write it down — undocumented cleanup is future confusion."]))

# 306 — required anti-affinity unsatisfiable
name = "authz"
aff = '''          # HA policy applied fleet-wide by the resilience initiative
'''
dep306_bad = deploy(name).replace("    spec:\n      containers:", '''    spec:
      affinity:
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            - labelSelector:
                matchLabels: { app: authz }
              topologyKey: kubernetes.io/hostname
      containers:''')
dep306_good = dep306_bad.replace('''          requiredDuringSchedulingIgnoredDuringExecution:
            - labelSelector:
                matchLabels: { app: authz }
              topologyKey: kubernetes.io/hostname''','''          preferredDuringSchedulingIgnoredDuringExecution:
            - weight: 100
              podAffinityTerm:
                labelSelector:
                  matchLabels: { app: authz }
                topologyKey: kubernetes.io/hostname''')
S.append(dict(sid="306-anti-affinity", title="Authz at half strength — HA policy vs. physical reality",
  level="senior", minutes=35, project=P_CAP, issue_type="Bug",
  key="CAP-4971", prio="P1", labels=["affinity","scheduling","ha-policy"],
  ticket_title="Authz 1/2 Ready — required anti-affinity unsatisfiable on current topology",
  summary="The resilience initiative demands one replica per node. There is one node. Choose wisely.",
  body=bug_body(
    "Authz runs 1 of 2 replicas. The fleet-wide HA policy added REQUIRED pod anti-affinity (one replica per host) — correct on the 12-node production fleet, impossible on this single-node environment. The second pod will be Pending forever.",
    "Acme Retail primary cluster (1 node), namespace default.",
    ["kubectl get pods -l app=authz — one Running, one Pending.",
     "kubectl describe the Pending pod — 'didn't match pod anti-affinity rules'.",
     "kubectl get nodes — count them. Now re-read the policy's topologyKey."],
    "both replicas Ready here, while spread REMAINS preferred where topology allows.",
    "Soften required → preferred anti-affinity for this environment class (the standard pattern), verify 2/2, commit with a note distinguishing fleet vs single-node policy."),
  tags=["affinity","scheduling"], repo=name, seed=2306,
  broken={"manifests/app.yaml": dep306_bad + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": dep306_bad + "---\n" + svc(name),
              "README.md": f"# {name}\nHA policy: replicas spread across nodes (fleet assumption: n>=2 nodes).\n"},
  solution={"00-fixed.yaml": dep306_good},
  repo_fix={"k8s/app.yaml": dep306_good + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "k8s/app.yaml", r'preferredDuringSchedulingIgnoredDuringExecution')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_SENIOR,
  hints=["One Pending pod with an affinity message: the scheduler is obeying, not failing.",
         "required means 'never violate' — even when the alternative is not running at all.",
         "preferred keeps the spread intent AND the availability. Know when each is right."]))

# 307 — nodeSelector ghost label
name = "fraudcheck"
dep307_bad = deploy(name).replace("    spec:\n      containers:", '''    spec:
      nodeSelector:
        disktype: nvme
      containers:''')
dep307_good = deploy(name)
S.append(dict(sid="307-node-selector", title="Fraudcheck Pending — waiting for hardware this cluster never had",
  level="junior", minutes=25, project=P_CAP, issue_type="Bug",
  key="CAP-4977", prio="P2", labels=["nodeselector","labels","scheduling"],
  ticket_title="Fraudcheck unschedulable — nodeSelector targets a label no node carries",
  summary="The manifest came from the ML cluster, where nodes are labeled disktype=nvme. Here, they aren't.",
  body=bug_body(
    "Fraudcheck pods are Pending indefinitely. The manifest (imported from the ML team's cluster) pins pods to disktype=nvme nodes. No node here carries that label.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=fraudcheck — Pending.",
     "kubectl describe pod — 'didn't match Pod's node affinity/selector'.",
     "kubectl get nodes --show-labels — is the demanded label anywhere?"],
    "pods schedule on available nodes; 2/2 Ready; HTTP 200.",
    "Drop the imported selector (this build has no NVMe dependency — see repo), verify, commit."),
  tags=["scheduling","labels"], repo=name, seed=2307,
  broken={"manifests/app.yaml": dep307_bad + "---\n" + svc(name)},
  repo_files={"k8s/app.yaml": dep307_bad + "---\n" + svc(name),
              "README.md": f"# {name}\nNo local-disk dependency in this build (imported manifest — audit selectors).\n"},
  solution={"00-fixed.yaml": dep307_good},
  repo_fix={"k8s/app.yaml": dep307_good + "---\n" + svc(name)},
  probes=[http_probe(name), ready_probe(name),
          repo_probe(name, "k8s/app.yaml", r'spec:\s*\n      containers:')],
  sym=[f"{name}-http-200", f"{name}-ready"], root=[f"{name}-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["Pending + selector message: the pod demands something. What exactly?",
         "--show-labels on the nodes. Ghost labels ride in on imported manifests.",
         "Remove the demand or satisfy it. The repo says which."]))

# 309 — runaway job parallelism vs cpu quota
name = "reindex"
q309 = '''apiVersion: v1
kind: ResourceQuota
metadata:
  name: cpu-cap
  namespace: default
spec:
  hard:
    requests.cpu: "2"
'''
appdep = deploy("searchfront").replace('requests: { cpu: "25m", memory: "32Mi" }', 'requests: { cpu: "100m", memory: "32Mi" }')
job_bad = '''apiVersion: batch/v1
kind: Job
metadata:
  name: reindex
  namespace: default
spec:
  parallelism: 10
  completions: 4
  backoffLimit: 6
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: worker
          image: alpine:3.21
          command: ["sh", "-c", "echo indexing shard; sleep 2; echo done"]
          resources:
            requests: { cpu: "1", memory: "32Mi" }
            limits: { cpu: "1", memory: "64Mi" }
'''
job_good = job_bad.replace("parallelism: 10", "parallelism: 2").replace(
  'requests: { cpu: "1", memory: "32Mi" }', 'requests: { cpu: "200m", memory: "32Mi" }').replace(
  'limits: { cpu: "1", memory: "64Mi" }', 'limits: { cpu: "500m", memory: "64Mi" }')
S.append(dict(sid="309-job-parallelism", title="The reindex job has been 'almost done' for four days",
  level="senior", minutes=35, project=P_CAP, issue_type="Task",
  key="CAP-4984", prio="P2", labels=["job","parallelism","quota","batch"],
  ticket_title="Finish the search reindex inside the namespace CPU budget",
  summary="Ten parallel workers, one CPU each, in a namespace budgeted for two CPUs total. The math has been failing for days.",
  body=task_body(
    "Complete the search reindex Job (4 completions) within the namespace CPU quota, without starving the serving workload.",
    "The reindex Job was configured for the batch cluster: parallelism 10, 1 CPU per worker. This namespace has requests.cpu: 2 total, of which the search frontend uses 0.2. Workers can't schedule; the Job spins forever; search relevance degrades daily.",
    ["Diagnose: describe the Job's pods/ReplicaSet — quota denials on requests.cpu.",
     "Re-plan the batch: parallelism × per-worker request must fit the remaining budget (≈1.8 CPU).",
     "Jobs are immutable — delete and re-create with the corrected spec.",
     "End state: Job COMPLETE (4/4), search frontend untouched, corrected spec committed."]),
  tags=["batch","quota"], repo=name, seed=2309,
  broken={"manifests/00-quota.yaml": q309, "manifests/05-app.yaml": appdep + "---\n" + svc("searchfront"),
          "manifests/10-job.yaml": job_bad},
  repo_files={"k8s/job.yaml": job_bad, "k8s/app.yaml": appdep + "---\n" + svc("searchfront"),
              "README.md": "# reindex\nBatch budget: whatever the namespace quota leaves after searchfront (0.2 CPU).\n"},
  solution={"00-job-fixed.yaml": job_good},
  repo_fix={"k8s/job.yaml": job_good},
  probes=[{"id": "reindex-complete", "kind": "k8s-resource", "params": {
            "group": "batch", "version": "v1", "resource": "jobs",
            "name": "reindex", "namespace": "default",
            "assert": "status.succeeded >= 4", "retries": 3, "timeout_s": 10}},
          ready_probe("searchfront", id="searchfront-ready"),
          repo_probe(name, "k8s/job.yaml", r'parallelism: 2', id="reindex-fix-in-repo")],
  sym=["reindex-complete"], root=["reindex-fix-in-repo"], weights=W_SENIOR,
  hints=["The Job isn't slow — its workers are being REFUSED. Check quota events.",
         "Batch math: parallelism × request ≤ budget − serving. Solve for parallelism.",
         "Jobs are immutable. Delete, fix, re-create.",
         "Completions matter, not speed. 2 workers finishing beats 10 workers never starting."]))

for sc in S:
    emit(sc)
print("part 2 (NET+CAP):", len(S))
