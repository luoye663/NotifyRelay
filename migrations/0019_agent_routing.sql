ALTER TABLE agent_groups ADD COLUMN strategy TEXT NOT NULL DEFAULT 'capacity'
    CHECK (strategy IN ('capacity','latency'));
