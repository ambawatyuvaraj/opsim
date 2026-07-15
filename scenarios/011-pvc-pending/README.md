# 011-pvc-pending — Avatar uploads are down (junior)

Users can't upload avatars. The uploads pod never starts — storage never arrives.

Static-fault scenario (SCENARIO_SPEC §4). Solution convention: `solution/*.yaml` applied in order, `solution/*.sh` executed, `solution/repo-fix/<repo>/` committed to the seeded repo.
