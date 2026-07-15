#!/bin/sh
kubectl -n default delete deploy compare-exp --ignore-not-found
kubectl -n default delete cm compare-exp-nginx --ignore-not-found
