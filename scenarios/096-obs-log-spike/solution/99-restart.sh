#!/bin/sh
kubectl -n default rollout restart deploy/gateway
kubectl -n default rollout status deploy/gateway --timeout=120s
