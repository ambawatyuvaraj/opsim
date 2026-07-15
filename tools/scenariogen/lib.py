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

