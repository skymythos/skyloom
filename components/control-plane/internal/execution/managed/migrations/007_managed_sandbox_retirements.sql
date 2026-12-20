CREATE TABLE IF NOT EXISTS managed_sandbox_retirements (
    cluster_id TEXT NOT NULL,
    sandbox_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    sandbox_incarnation INTEGER NOT NULL,
    writer_epoch BIGINT NOT NULL,
    retry_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '30 seconds',
    deleted_at TIMESTAMPTZ,
    PRIMARY KEY (cluster_id, sandbox_id)
);

CREATE INDEX IF NOT EXISTS managed_sandbox_retirements_due_idx
    ON managed_sandbox_retirements (retry_at, cluster_id, sandbox_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS managed_runs_sandbox_binding_idx
    ON managed_runs (cluster_id, sandbox_id)
    WHERE sandbox_id <> '';

CREATE OR REPLACE FUNCTION managed_lock_sandbox_instance(cluster text, sandbox text) RETURNS void
LANGUAGE sql VOLATILE AS $$
    SELECT pg_advisory_xact_lock(hashtextextended(length(cluster)::text || ':' || cluster || sandbox, 7261));
$$;

CREATE OR REPLACE FUNCTION managed_guard_sandbox_binding() RETURNS trigger
LANGUAGE plpgsql VOLATILE AS $$
BEGIN
    IF NEW.sandbox_id = '' THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.cluster_id = OLD.cluster_id AND NEW.sandbox_id = OLD.sandbox_id THEN
        RETURN NEW;
    END IF;
    PERFORM managed_lock_sandbox_instance(NEW.cluster_id, NEW.sandbox_id);
    IF EXISTS (
        SELECT 1 FROM managed_sandbox_retirements
        WHERE cluster_id = NEW.cluster_id AND sandbox_id = NEW.sandbox_id
    ) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER managed_guard_sandbox_binding
    BEFORE INSERT OR UPDATE OF cluster_id, sandbox_id ON managed_runs
    FOR EACH ROW EXECUTE FUNCTION managed_guard_sandbox_binding();

CREATE OR REPLACE FUNCTION managed_guard_sandbox_retirement() RETURNS trigger
LANGUAGE plpgsql VOLATILE AS $$
BEGIN
    PERFORM managed_lock_sandbox_instance(NEW.cluster_id, NEW.sandbox_id);
    IF EXISTS (
        SELECT 1 FROM managed_runs
        WHERE cluster_id = NEW.cluster_id AND sandbox_id = NEW.sandbox_id AND sandbox_id <> ''
    ) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER managed_guard_sandbox_retirement
    BEFORE INSERT ON managed_sandbox_retirements
    FOR EACH ROW EXECUTE FUNCTION managed_guard_sandbox_retirement();
