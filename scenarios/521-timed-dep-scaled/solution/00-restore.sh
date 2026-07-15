#!/bin/sh
kubectl -n default scale deploy/indexer --replicas=2
kubectl -n default rollout status deploy/indexer --timeout=120s
