#!/usr/bin/env sh
# Deploy checkout to the current kube-context.
set -eu
kubectl apply -f k8s/
kubectl -n default rollout status deployment/checkout --timeout=120s
