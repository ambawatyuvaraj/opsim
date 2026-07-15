#!/bin/sh
kubectl -n default rollout restart deploy/estimator
kubectl -n default rollout status deploy/estimator --timeout=120s
