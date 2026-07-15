#!/bin/sh
kubectl -n default rollout restart deploy/orders-api
kubectl -n default rollout status deploy/orders-api --timeout=180s
