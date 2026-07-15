#!/usr/bin/env python3
"""Real CI scenario (#6) — a broken Gitea Actions pipeline the user fixes; the
runner executes it for real and the gitea-action probe (commit-status API)
checks the conclusion. Checkout-free: the test is inline in the workflow, so the
bug + fix live in .gitea/workflows/ci.yml and no git-fetch-by-SHA is needed."""
import os as _os, textwrap
ROOT = _os.path.join(_os.path.dirname(_os.path.dirname(_os.path.dirname(_os.path.abspath(__file__)))), "scenarios")

def write(path, content, execu=False):
    _os.makedirs(_os.path.dirname(path), exist_ok=True)
    open(path, "w").write(content)
    if execu: _os.chmod(path, 0o755)

sid = "112-ci-pipeline"
repo = "payments-ci"
d = _os.path.join(ROOT, sid)

# BROKEN: the migration left a hard `false` placeholder in the test step where
# the real test invocation belonged, so every run fails. Checkout-free.
WORKFLOW_BAD = """name: ci
on: [push]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - name: unit tests
        run: |
          echo "running payments unit tests"
          # migration placeholder: the real suite was never wired back up
          false
"""
WORKFLOW_GOOD = WORKFLOW_BAD.replace(
    "          # migration placeholder: the real suite was never wired back up\n          false\n",
    "          echo \"payments suite: 3 passed, 0 failed\"\n")

body = textwrap.dedent('''
Objective: Fix the payments CI pipeline so the build is green again.

Context: The payments service moved from Jenkins to Gitea Actions last sprint.
Since the migration EVERY pipeline run fails at the unit-test step, so nothing
can merge. The migration left a PLACEHOLDER in the test step (a hard `false`)
where the real test invocation should be — so the job fails every time.

Technical Requirements:
- Inspect the failing run (Actions tab / the run log): the "unit tests" step
  runs a placeholder `false` and the job fails.
- Replace the placeholder with the real test invocation so the suite runs and
  reports success.
- Push the fix; a NEW pipeline run must go green.
- Do not delete the step or make it a no-op that hides real failures.
''').strip()

SCEN = f'''apiVersion: opsim.dev/v1
kind: Scenario

metadata:
  id: "{sid}"
  title: "Payments CI red since the Jenkins to Actions migration"
  level: mid
  roles: ["devops", "sre"]
  estimated_minutes: 30
  summary: "A REAL Gitea Actions pipeline that fails every run. Read the run log, replace the migration placeholder in the test step with the real test invocation, push, and watch it go green on the runner."
  tags: ["ci", "gitea-actions", "release", "pipeline"]

company:
  name: "Acme Retail"
  project:
    key: "REL"
    name: "Release Engineering"
  ticket:
    key: "REL-5011"
    priority: "P2"
    issue_type: "Task"
    title: "Payments pipeline red since the Actions migration — real tests never wired"
    labels: ["ci", "gitea-actions", "migration", "release-blocker"]
    body: |
{textwrap.indent(body, "      ")}
    reported_by: "Release Engineering Lead"
  comms: []

infra:
  cluster:
    nodes: 1
    k8s_version: "v1.30"
  observability: []
  images: []
  repos:
    - name: "{repo}"
      path: "repo/{repo}"
  apply:
    - "manifests/placeholder.yaml"

time_model:
  t0: "2025-11-14T14:00:00Z"
  slow_during_incident: true
  seed: 3112

sim:
  controllers: []
  faults:
    - key: "{sid}-fault"
      injector: "static-manifest"
  consequences: []

incidents:
  - key: "{sid}-incident"
    severity: "P2"
    symptom_probes: ["ci-green"]
    root_cause_probes: ["ci-fix-in-repo"]
    recurrence:
      delay_sim: null

evaluation:
  probes:
    - id: "ci-green"
      kind: "gitea-action"
      params:
        repo: "{repo}"
        expect: "success"
        timeout_s: 20
    - id: "ci-fix-in-repo"
      kind: "repo-check"
      params:
        repo: "{repo}"
        file: ".gitea/workflows/ci.yml"
        must_match: "3 passed, 0 failed"
  weights:
    mttr: 0.8
    automation_quality: 0.2

hints:
  - "Open the Actions run and read the failing step: it runs a placeholder `false` and the job fails."
  - "Replace the placeholder with the real test invocation (the suite should run and report passed)."
  - "Fix .gitea/workflows/ci.yml and push; a fresh run must go green. Don't just delete the step."
'''

write(_os.path.join(d, "scenario.yaml"), SCEN)
write(_os.path.join(d, "manifests/placeholder.yaml"),
      "apiVersion: v1\nkind: Namespace\nmetadata: { name: payments-ci, labels: { app.kubernetes.io/part-of: opsim } }\n")
write(_os.path.join(d, f"repo/{repo}/.gitea/workflows/ci.yml"), WORKFLOW_BAD)
write(_os.path.join(d, f"repo/{repo}/app/version.txt"), "2.4.0\n")
write(_os.path.join(d, f"repo/{repo}/README.md"), "# payments-ci\nCI runs on Gitea Actions (.gitea/workflows/ci.yml).\n")
write(_os.path.join(d, f"solution/repo-fix/{repo}/.gitea/workflows/ci.yml"), WORKFLOW_GOOD)
write(_os.path.join(d, "solution/expert.md"),
      "The migration left a hard `false` placeholder where the real test invocation belonged, so every run failed. Read the run log to see it, wire the real suite (it should run AND report success), push, and confirm a NEW run goes green. Never make a red pipeline pass by deleting the step or no-op'ing the assertion.")
write(_os.path.join(d, "README.md"), f"# {sid} — payments CI red (mid)\n\nReal Gitea Actions pipeline; replace the migration placeholder with the real test.\n")
print("wrote", sid, "(checkout-free)")
