package diagnosticexecution

import "github.com/jackc/pgx/v5/pgxpool"

var DigestBytes = digestBytes

func PoolForTest(r *PostgresRepository) *pgxpool.Pool { return r.pool }
