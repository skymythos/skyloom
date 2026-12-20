CREATE TABLE IF NOT EXISTS external_secret_lease_transactions (
    provider_instance_id text NOT NULL,
    transaction_id text NOT NULL,
    reservation_id text NOT NULL UNIQUE REFERENCES secret_lease_reservations(reservation_id),
    references_sha256 text NOT NULL CHECK (references_sha256 ~ '^[0-9a-f]{64}$'),
    references_json jsonb NOT NULL,
    state text NOT NULL CHECK (state IN ('prepared','committed','aborted')),
    created_at timestamptz NOT NULL,
    finalized_at timestamptz,
    PRIMARY KEY (provider_instance_id, transaction_id)
);

CREATE INDEX IF NOT EXISTS external_secret_lease_transactions_reservation_idx
    ON external_secret_lease_transactions (reservation_id);
