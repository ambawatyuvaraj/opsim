#!/bin/sh
kubectl -n default rollout restart deploy/storelocator
kubectl -n default rollout status deploy/storelocator --timeout=120s
