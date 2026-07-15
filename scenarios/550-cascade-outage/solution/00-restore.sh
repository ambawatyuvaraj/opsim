#!/bin/sh
kubectl -n default scale deploy/inventory --replicas=2
kubectl -n default scale deploy/recommender --replicas=2
kubectl -n default rollout status deploy/inventory --timeout=120s
kubectl -n default rollout status deploy/recommender --timeout=120s
