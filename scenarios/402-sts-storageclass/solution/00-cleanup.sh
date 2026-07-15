#!/bin/sh
kubectl -n default delete sts metricsdb --ignore-not-found
kubectl -n default delete pvc data-metricsdb-0 --ignore-not-found
