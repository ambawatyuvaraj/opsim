#!/bin/sh
# after freeing the quota slot the RS sits in retry backoff; deleting it makes
# the Deployment create a FRESH RS immediately (no backoff, no surge past quota)
kubectl -n default delete rs -l app=exports-v2
kubectl -n default rollout status deploy/exports-v2 --timeout=180s
