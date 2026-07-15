-- 0002 — Jira-style project/category metadata on tickets (SCENARIO_SPEC §2
-- company.project / ticket.issue_type / ticket.labels; homepage categories).
ALTER TABLE tickets ADD COLUMN project_key  text NOT NULL DEFAULT '';
ALTER TABLE tickets ADD COLUMN project_name text NOT NULL DEFAULT '';
ALTER TABLE tickets ADD COLUMN issue_type   text NOT NULL DEFAULT 'Task';
ALTER TABLE tickets ADD COLUMN labels       jsonb NOT NULL DEFAULT '[]'::jsonb;
