#!/bin/sh
kubectl -n default rollout restart deploy/portal
kubectl -n default rollout status deploy/portal --timeout=120s
