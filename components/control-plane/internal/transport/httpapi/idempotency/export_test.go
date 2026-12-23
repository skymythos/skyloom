package idempotency

import "github.com/jackc/pgx/v5/pgxpool"

func PoolForTest(s *PostgresStore) *pgxpool.Pool { return s.pool }
