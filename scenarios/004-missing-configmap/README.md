# 004-missing-configmap — Profile service stuck in ContainerCreating… then erroring (intern)

Profile pods can't start: something they need at boot doesn't exist.

Static-fault scenario (SCENARIO_SPEC §4). Solution convention: `solution/*.yaml` applied in order, `solution/*.sh` executed, `solution/repo-fix/<repo>/` committed to the seeded repo.
