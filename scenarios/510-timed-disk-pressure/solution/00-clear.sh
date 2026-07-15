#!/bin/sh
kubectl -n default rollout status deploy/archiver --timeout=120s
kubectl -n default exec deploy/archiver -- sh -c 'rm -f /data/audit.dump'
