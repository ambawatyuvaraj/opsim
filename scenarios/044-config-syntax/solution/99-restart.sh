#!/bin/sh
kubectl -n default rollout restart deploy/landing
kubectl -n default rollout status deploy/landing --timeout=120s
