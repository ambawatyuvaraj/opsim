#!/usr/bin/env python3
"""Sim-driven content pass, wave D — two more fault FLAVOURS (readiness break,
main-service bad rollout) using reliable rollout-based injection."""
import importlib.util, os as _os
spec = importlib.util.spec_from_file_location("gA",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "gen_simdriven.py"))
A = importlib.util.module_from_spec(spec); spec.loader.exec_module(A)
deploy, svc, http_probe, ready_probe, repo_probe = A.deploy, A.svc, A.http_probe, A.ready_probe, A.repo_probe
bug_body, timed, emit, app = A.bug_body, A.timed, A.emit, A.app
P_OPS,P_REL = A.P_OPS,A.P_REL
W_MID,W_SENIOR,HOUR = A.W_MID,A.W_SENIOR,A.HOUR

S = []

# ---- 513 readiness path breaks mid-shift (ApplyManifest patches the Deployment) + recurs ----
good513 = deploy("sessions") + "---\n" + svc("sessions")
bad513 = deploy("sessions").replace('httpGet: { path: "/", port: 80 }', 'httpGet: { path: "/alive", port: 80 }') + "---\n" + svc("sessions")
S.append(dict(sid="513-timed-readiness-break", title="Sessions drops out of rotation mid-shift — pods Running, 0 endpoints",
  level="mid", minutes=30, project=P_OPS, issue_type="Incident", key="OPS-7018", prio="P1",
  labels=["kubernetes","readiness","sim-clock","no-endpoints"],
  ticket_title="Sessions serving 0 endpoints mid-shift — readiness started failing on a path the app doesn't serve",
  summary="A change points readiness at a path the app doesn't serve. Pods stay Running but leave rotation. Fix the probe and codify.",
  body=bug_body(
    "Sessions traffic started failing mid-shift. The pods are Running — not crashing — but the Deployment reports 0/2 Ready and the Service has no endpoints. A change moved the readiness path to one the app doesn't serve.",
    "Acme Retail primary cluster, namespace default; sessions.",
    ["kubectl get pods -l app=sessions -w — Running but READY drops to 0/1.",
     "kubectl describe pod — readiness failing with 404 on a path; which path, and does the app serve it?",
     "Point readiness back at a served path and codify."],
    "readiness passes on a real endpoint, 2/2 Ready, endpoints populated, HTTP 200; codified.",
    "Fix the readiness path and commit it."),
  tags=["kubernetes","sim-clock"], repo="sessions", seed=7513, recur=int(0.15*HOUR),
  controllers=[timed("ApplyManifest", 0.03, {"manifest": bad513, "revert_manifest": good513})],
  broken={"manifests/app.yaml": good513},
  repo_files={"k8s/app.yaml": good513, "README.md":"# sessions\nServes on / — no /alive route.\n"},
  solution={"00-restore.yaml": good513},
  repo_fix={"k8s/app.yaml": deploy("sessions").replace('httpGet: { path: "/", port: 80 }','httpGet: { path: "/", port: 80 }  # readiness path pinned OPS-7018') + "---\n" + svc("sessions")},
  probes=[http_probe("sessions"), ready_probe("sessions"),
          repo_probe("sessions","k8s/app.yaml", r'pinned OPS-7018')],
  sym=["sessions-http-200","sessions-ready"], root=["sessions-fix-in-repo"], weights=W_MID,
  hints=["Running != Ready. What gate decides Ready? Watch it drop with -w.",
         "describe: readiness 404 on a path the app doesn't serve. Align it with reality.",
         "Pin the readiness path in the repo so a reconcile can't re-break it."]))

# ---- 503 main-service bad rollout mid-shift (PatchImage + Recreate) + recurs ----
good503 = deploy("checkout").replace("spec:\n  replicas: 2","spec:\n  strategy: { type: Recreate }\n  replicas: 2") + "---\n" + svc("checkout")
S.append(dict(sid="503-timed-bad-rollout", title="Checkout goes down mid-shift after an unlogged image change",
  level="mid", minutes=30, project=P_REL, issue_type="Incident", key="REL-7012", prio="P1",
  labels=["release","rollout","imagepull","sim-clock","production-issue"],
  ticket_title="Checkout ErrImagePull mid-shift — an image rolled out that no one logged",
  summary="A bad image rolls onto the MAIN checkout service on the clock. Roll it back fast (checkout is revenue) and pin it.",
  body=bug_body(
    "Checkout went down mid-shift: pods can't pull their image. No deploy is on the board. This is the main revenue path — restore it fast, then make sure it can't recur.",
    "Acme Retail primary cluster, namespace default; checkout (Recreate strategy).",
    ["kubectl get deploy checkout -w — the image changed; when?",
     "describe the pod for the bad tag; roll back to the known-good image.",
     "Pin the good image in the repo so a reconcile can't regress it."],
    "checkout on the known-good image, 2/2 Ready, HTTP 200; codified.",
    "Roll the image back and pin it in the repo (live-only recurs)."),
  tags=["release","sim-clock"], repo="checkout", seed=7503, recur=int(0.15*HOUR),
  controllers=[timed("PatchImage", 0.03, {"namespace":"default","deployment":"checkout","container":"checkout","image":"acme/checkout:bad","restore_image":"nginx:1.27-alpine"})],
  broken={"manifests/app.yaml": good503},
  repo_files={"k8s/app.yaml": good503, "README.md":"# checkout\nKnown-good image: nginx:1.27-alpine (pin it).\n"},
  solution={"00-rollback.yaml": good503},
  repo_fix={"k8s/app.yaml": deploy("checkout").replace("spec:\n  replicas: 2","spec:\n  strategy: { type: Recreate }\n  replicas: 2").replace("image: nginx:1.27-alpine","image: nginx:1.27-alpine  # pinned REL-7012") + "---\n" + svc("checkout")},
  probes=[http_probe("checkout"), ready_probe("checkout"),
          repo_probe("checkout","k8s/app.yaml", r'pinned REL-7012')],
  sym=["checkout-http-200","checkout-ready"], root=["checkout-fix-in-repo"], weights=W_MID,
  hints=["Down mid-shift, no deploy logged — find WHEN the image changed with -w.",
         "Roll back to the known-good image fast; this is revenue.",
         "Pin the image in the repo so a reconcile can't regress it."]))

if __name__ == "__main__":
    for sc in S:
        emit(sc)
    print("sim-driven wave D:", len(S))
