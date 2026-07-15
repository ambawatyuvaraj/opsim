#!/bin/sh
kubectl -n default delete pod debug-shell-leftover --ignore-not-found
