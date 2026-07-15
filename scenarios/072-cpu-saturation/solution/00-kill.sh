#!/bin/sh
kubectl -n default rollout status deploy/recommender --timeout=120s
kubectl -n default exec deploy/recommender -- sh -c "pkill -f '[o]psim_cpuload' 2>/dev/null; rm -f /tmp/opsim-cpu.on; true"
