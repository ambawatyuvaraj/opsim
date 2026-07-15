# scenariogen — scenario catalog generators

The generated portion of the scenario catalog (everything except the
hand-authored reference scenarios 001/010/020/050) is produced from these
Python generators. Editing a generated `scenario.yaml` by hand will be
overwritten on the next regeneration — edit the generator instead.

## Layout
- `lib.py`        shared helpers: manifest builders, probe/ticket helpers, `emit()`.
- `gen_wave1.py`  the first intern/junior/mid/senior/staff wave (002–006, 011–013, 021, 030, 040).
- `gen_ops_rel.py` OPS 041–048, REL 103–111.
- `gen_net_cap.py` NET 203–210, CAP 301–309.
- `gen_data.py`   DATA 401–409 (real PostgreSQL).
- `gen_infra.py`  INFRA 051–060 (real Terraform/OpenTofu on LocalStack).

## Regenerate everything
```
./run-all.sh
cd ../../backend && go test ./internal/scenario/   # validate
```

## Conventions consumed by the acceptance harness (TESTING.md §4)
- `solution/*.yaml` — kubectl-applied in filename order (delete+apply for immutables).
- `solution/*.sh`   — executed with KUBECONFIG set (rollout restarts, cleanups).
- `solution/repo-fix/<repo>/**` — committed to the seeded repo (repo-check credit).
- `solution/tf/*`   — terraform story: written into a repo clone in the jump box, `init`+`apply`, pushed.
