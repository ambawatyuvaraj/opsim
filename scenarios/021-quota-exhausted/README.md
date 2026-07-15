# 021-quota-exhausted — Exports can't scale for month-end (mid)

Exports needs 3 replicas for month-end. Two of them will never appear.

Static-fault scenario (SCENARIO_SPEC §4). Solution convention: `solution/*.yaml` applied in order, `solution/*.sh` executed, `solution/repo-fix/<repo>/` committed to the seeded repo.
