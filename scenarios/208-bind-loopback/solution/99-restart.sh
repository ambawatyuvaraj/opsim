#!/bin/sh
kubectl -n default rollout restart deploy/vouchers
kubectl -n default rollout status deploy/vouchers --timeout=120s
