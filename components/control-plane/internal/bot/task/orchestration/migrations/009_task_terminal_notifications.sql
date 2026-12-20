CREATE TABLE IF NOT EXISTS task_terminal_notifications (
    task_id TEXT NOT NULL,
    execution_generation INTEGER NOT NULL,
    delivery_id UUID NOT NULL UNIQUE,
    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_token UUID,
    attempts INTEGER NOT NULL DEFAULT 0,
    delivered_at TIMESTAMPTZ,
    PRIMARY KEY (task_id, execution_generation),
    FOREIGN KEY (task_id, execution_generation)
        REFERENCES task_terminal_learning_snapshots(task_id, execution_generation) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS task_terminal_notifications_due
    ON task_terminal_notifications (available_at, task_id, execution_generation)
    WHERE delivered_at IS NULL;
