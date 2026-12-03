-- Products for load tests: ids 11..510 next to the ten demo products.
INSERT INTO products (name, price, stock)
SELECT 'Товар для нагрузки ' || n, 1000 + n * 10, 1000000
FROM generate_series(1, 500) AS n
WHERE NOT EXISTS (SELECT 1 FROM products WHERE name = 'Товар для нагрузки 1');

-- Ten last items for the rush scenario.
UPDATE products SET stock = 10 WHERE id = 10;
