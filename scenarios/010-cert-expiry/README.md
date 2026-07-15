# 010 — Payment gateway certificate expires today (junior)

First sim-clock scenario (Phase 2): the fault is not present at t0 — the
CertExpiry controller makes the REAL TLS secret expire when sim-time crosses
t0+2h (SIMULATION_ENGINE §3.3). Proactive rotation avoids the outage entirely;
reactive rotation restores it. Teaches: cert inspection, secret rotation,
rollout restart, and codifying ops in the runbook.
