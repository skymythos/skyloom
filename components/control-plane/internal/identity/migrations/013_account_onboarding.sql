CREATE TABLE IF NOT EXISTS account_onboarding (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    version integer NOT NULL CHECK (version = 1),
    setup_completed boolean NOT NULL DEFAULT false,
    tour_completed boolean NOT NULL DEFAULT false,
    tour_dismissed boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    CHECK (setup_completed OR NOT (tour_completed OR tour_dismissed))
);
