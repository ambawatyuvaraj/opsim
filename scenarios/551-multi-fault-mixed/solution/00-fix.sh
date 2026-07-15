#!/bin/sh
kubectl -n default set image deploy/portal2 portal2=nginx:1.27-alpine
kubectl -n default scale deploy/accounts --replicas=2
kubectl -n default rollout status deploy/portal2 --timeout=120s
kubectl -n default rollout status deploy/accounts --timeout=120s
