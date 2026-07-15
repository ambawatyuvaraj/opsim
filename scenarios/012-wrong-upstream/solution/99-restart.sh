#!/bin/sh
kubectl -n default rollout restart deploy/storefront
kubectl -n default rollout status deploy/storefront --timeout=120s
