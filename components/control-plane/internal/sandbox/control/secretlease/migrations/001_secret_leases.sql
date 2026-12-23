CREATE TABLE IF NOT EXISTS secret_lease_reservations (
    reservation_id text PRIMARY KEY,
    state text NOT NULL CHECK (state IN ('prepared', 'committed', 'aborted')),
    created_at timestamptz NOT NULL,
    finalized_at timestamptz
);

CREATE TABLE IF NOT EXISTS secret_leases (
    lease_id text PRIMARY KEY,
    audience text NOT NULL CHECK (audience <> ''),
    expires_at timestamptz NOT NULL,
    one_time boolean NOT NULL,
    bindings text[] NOT NULL CHECK (cardinality(bindings) > 0),
    key_version text NOT NULL CHECK (key_version <> ''),
    material_ciphertext text,
    consumed_at timestamptz,
    revoked_at timestamptz,
    reservation_id text REFERENCES secret_lease_reservations(reservation_id),
    created_at timestamptz NOT NULL,
    CHECK (material_ciphertext IS NOT NULL OR consumed_at IS NOT NULL OR revoked_at IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS secret_leases_expiry_idx
    ON secret_leases (expires_at)
    WHERE consumed_at IS NULL AND revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS secret_leases_reservation_idx
    ON secret_leases (reservation_id)
    WHERE reservation_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS secret_lease_reservation_items (
    reservation_id text NOT NULL REFERENCES secret_lease_reservations(reservation_id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 0),
    lease_id text NOT NULL REFERENCES secret_leases(lease_id),
    PRIMARY KEY (reservation_id, position)
);

CREATE INDEX IF NOT EXISTS secret_lease_reservation_items_lease_idx
    ON secret_lease_reservation_items (lease_id);
