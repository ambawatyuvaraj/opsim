#!/bin/sh
kubectl -n kube-system scale deploy/coredns --replicas=2
kubectl -n kube-system rollout status deploy/coredns --timeout=120s
sleep 5
