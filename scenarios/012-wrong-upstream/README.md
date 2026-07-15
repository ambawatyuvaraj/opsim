# 012-wrong-upstream — Storefront 502s on every page (junior)

The storefront proxies to a backend that 'does not exist'. It worked before the rename.

Static-fault scenario (SCENARIO_SPEC §4). Solution convention: `solution/*.yaml` applied in order, `solution/*.sh` executed, `solution/repo-fix/<repo>/` committed to the seeded repo.
