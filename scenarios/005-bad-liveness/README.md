# 005-bad-liveness — Basket service restarts every few seconds (intern)

Basket pods serve fine for seconds, then get killed. Again. And again.

Static-fault scenario (SCENARIO_SPEC §4). Solution convention: `solution/*.yaml` applied in order, `solution/*.sh` executed, `solution/repo-fix/<repo>/` committed to the seeded repo.
