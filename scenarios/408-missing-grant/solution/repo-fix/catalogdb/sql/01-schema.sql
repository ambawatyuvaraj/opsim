CREATE ROLE catalog_ro LOGIN PASSWORD 'ro-pass' NOSUPERUSER;
CREATE TABLE products (id SERIAL PRIMARY KEY, sku TEXT NOT NULL, price_cents INT NOT NULL);
INSERT INTO products (sku, price_cents) VALUES ('SKU-001', 1999), ('SKU-002', 4999);
GRANT SELECT ON products TO catalog_ro;
