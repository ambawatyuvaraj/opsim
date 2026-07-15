#!/bin/sh
set -e
kubectl -n default exec deploy/catalogdb -- psql -U postgres -d catalog -c 'GRANT SELECT ON products TO catalog_ro'
