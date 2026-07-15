#!/bin/sh
kubectl -n default scale deploy/inventory --replicas=2
kubectl -n default rollout status deploy/inventory --timeout=120s
