-- Queries for the core tables. Run `make sqlc` after changing this folder or
-- the migrations; the generated Go code is in internal/db/dbq.

-- name: CreateUser :one
INSERT INTO users (email, name) VALUES ($1, $2)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE lower(email) = lower(@email);
