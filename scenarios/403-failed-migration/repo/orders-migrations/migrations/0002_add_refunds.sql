CREATE TABEL refunds (
  id SERIAL PRIMARY KEY,
  order_id INT NOT NULL,
  amount_cents INT NOT NULL
);
INSERT INTO schema_migrations (version) VALUES ('0002');
