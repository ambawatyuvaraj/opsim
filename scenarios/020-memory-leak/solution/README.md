# Solution (author-only)

Real fix = `fixed-orders.yaml`: LEAK pinned "off" in source + memory limit
512Mi. Acceptance test: commit it to the seeded repo, `kubectl apply` it, and
the incident reaches Resolved with no further recurrence. The lazy path
(tested first) hot-patches LEAK=off live only → Mitigated → recurrence edge
fires after 2 sim-hours → Recurred.
