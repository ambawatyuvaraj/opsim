#!/usr/bin/env python3
"""Post-processor: add sim-arrival (infra.arrival) to change-induced scenarios so
their fault LANDS on the sim-clock (healthy at t0, re-broken via the generic
engine mechanism). Run AFTER the generators. Idempotent. Only for scenarios that
heal by apply-on-top (Deployment/Service spec changes) — not immutable resources
or ConfigMap-only faults. See docs/MASTER_SPEC ADR (sim-arrival)."""
import os as _os

ROOT = _os.path.join(_os.path.dirname(_os.path.dirname(_os.path.dirname(_os.path.abspath(__file__)))), "scenarios")

# {scenario_id: healthy_yaml (applied at t0 on top of the broken manifests)}
ARRIVAL = {
    "002-image-pull":     "solution/00-fixed.yaml",
    "041-bad-flag":       "solution/00-fixed.yaml",
    "042-readiness-path": "solution/00-fixed.yaml",
    "043-missing-env":    "solution/00-fixed.yaml",
    "047-entrypoint-typo":"solution/00-fixed.yaml",
    "048-scaled-to-zero": "solution/00-pricing-fixed.yaml",
    "103-pull-policy":    "solution/00-fixed.yaml",
    "106-port-mismatch":  "solution/00-svc-fixed.yaml",
    "203-port-name":      "solution/00-svc-fixed.yaml",
    "207-udp-proto":      "solution/00-svc-fixed.yaml",
    # batch 2 — more change-induced Deployment-spec faults
    "005-bad-liveness":   "solution/00-fixed.yaml",
    "090-jvm-heap":       "solution/00-fixed.yaml",
    "104-stuck-rollout":  "solution/00-fixed.yaml",
    "105-pull-secret":    "solution/00-fixed.yaml",
    "109-template-leak":  "solution/00-fixed.yaml",
    # NOT 111-canary-crash: dual stable+canary deployments don't heal-then-rebreak
    # via apply-on-top (maxUnavailable keeps the stable pod ready). Stays static.
}

# ConfigMap/Secret faults: a running pod doesn't reload the mounted config, so
# these need a rollout-restart of the consuming deployment(s) on BOTH heal and
# re-break (the restart-mode addendum to ADR-019). {sid: (healthy_yaml, [deploys])}
ARRIVAL_RESTART = {
    "012-wrong-upstream": ("solution/00-conf-fixed.yaml",    ["storefront"]),
    "044-config-syntax":  ("solution/00-conf-fixed.yaml",    ["landing"]),
    "096-obs-log-spike":  ("solution/00-conf-fixed.yaml",    ["gateway"]),
    "208-bind-loopback":  ("solution/00-conf-fixed.yaml",    ["vouchers"]),
    "210-upstream-port":  ("solution/00-conf-fixed.yaml",    ["storelocator"]),
    "205-dns-stub":       ("solution/00-coredns-fixed.yaml", ["kube-system/coredns", "partsfinder"]),
    "401-db-auth":        ("solution/00-secret-fixed.yaml",  ["orders-api"]),
}
AT_SIM_H = 0.03

# Arrival scoring is MTTR-forward: the fault LANDS and stays until the user
# fixes it, so raw availability is dominated by fault severity, not skill. Reward
# fast correct diagnosis + codification instead (matches the 500-series authored
# arrival scenarios). Sums to 1.0.
ARRIVAL_WEIGHTS = {
    "mttr": 0.3, "automation_quality": 0.25, "infra_correctness": 0.2,
    "availability": 0.15, "error_budget_burn": 0.1,
}

def swap_weights(s):
    """Replace the evaluation.weights block with the arrival profile."""
    lines = s.split("\n")
    out, i = [], 0
    while i < len(lines):
        if lines[i].strip() == "weights:" and lines[i].startswith("  "):
            out.append("  weights:")
            for k, v in ARRIVAL_WEIGHTS.items():
                out.append(f"    {k}: {v}")
            i += 1
            while i < len(lines) and (lines[i].startswith("    ") or lines[i].strip() == ""):
                if lines[i].strip() == "":  # keep a trailing blank between blocks
                    out.append(lines[i]); i += 1; break
                i += 1
            continue
        out.append(lines[i]); i += 1
    return "\n".join(out)

def apply(sid, healthy, restart=None):
    p = _os.path.join(ROOT, sid, "scenario.yaml")
    s = open(p).read()
    if "arrival:" not in s:  # idempotent: only insert the block once
        block = f'  arrival:\n    at_sim_h: {AT_SIM_H}\n    healthy: ["{healthy}"]\n'
        if restart:
            block += "    restart: [" + ", ".join(f'"{d}"' for d in restart) + "]\n"
        s = s.replace("\ntime_model:", "\n" + block + "\ntime_model:", 1)
    s = swap_weights(s)  # always MTTR-forward (safe to re-apply)
    open(p, "w").write(s)
    print("arrival + mttr-weights ->", sid, ("(restart " + ",".join(restart) + ")") if restart else "")

if __name__ == "__main__":
    for sid, healthy in ARRIVAL.items():
        apply(sid, healthy)
    for sid, (healthy, restart) in ARRIVAL_RESTART.items():
        apply(sid, healthy, restart)
    print("sim-arrival applied to", len(ARRIVAL) + len(ARRIVAL_RESTART))
