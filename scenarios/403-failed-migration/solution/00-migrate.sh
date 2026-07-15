#!/bin/sh
set -e
kubectl -n default exec deploy/ordersdb -- sh -c "PGPASSWORD=acme-db-local psql -U postgres -d orders -v ON_ERROR_STOP=1 -c 'CREATE TABLE IF NOT EXISTS schema_migrations (version text primary key)' -c 'CREATE TABLE IF NOT EXISTS refunds (id SERIAL PRIMARY KEY, order_id INT NOT NULL, amount_cents INT NOT NULL)' -c \"INSERT INTO schema_migrations (version) VALUES ('0002') ON CONFLICT DO NOTHING\""
