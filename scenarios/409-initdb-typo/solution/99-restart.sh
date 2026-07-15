#!/bin/sh
kubectl -n default rollout restart deploy/eventsdb
kubectl -n default rollout status deploy/eventsdb --timeout=180s
sleep 8
