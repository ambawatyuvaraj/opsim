#!/bin/sh
kubectl -n default rollout status deploy/ledger --timeout=120s
kubectl -n default exec deploy/ledger -- sh -c 'rm -f /data/debug.dump'
