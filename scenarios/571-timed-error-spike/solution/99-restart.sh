#!/bin/sh
kubectl -n default rollout restart deploy/edge
kubectl -n default rollout status deploy/edge --timeout=120s
