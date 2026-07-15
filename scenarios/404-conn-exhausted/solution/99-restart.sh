#!/bin/sh
kubectl -n default rollout restart deploy/ordersdb
kubectl -n default rollout status deploy/ordersdb --timeout=180s
sleep 8
