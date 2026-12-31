BEGIN;
SET LOCAL search_path = kci;

-- Existing repositories stay in local simulation mode until explicitly enrolled.
-- Updating these columns takes the configuration lock and fences outstanding runs.
ALTER TABLE installation
    ADD COLUMN github_installation bigint CHECK (github_installation > 0),
    ADD COLUMN github_org bigint CHECK (github_org > 0),
    ADD CHECK ((github_installation IS NULL) = (github_org IS NULL)),
    ADD UNIQUE (github_installation, github_org);
ALTER TABLE repositories
    ADD COLUMN github_installation bigint,
    ADD COLUMN github_org bigint,
    ADD COLUMN github_name text,
    ADD COLUMN github_mode text,
    ADD COLUMN github_team text,
    ADD COLUMN github_bot bigint,
    ADD FOREIGN KEY (github_installation, github_org) REFERENCES installation(github_installation, github_org),
    ADD CONSTRAINT github_scope CHECK (
        (github_mode IS NULL AND github_installation IS NULL AND github_org IS NULL
         AND github_name IS NULL AND github_team IS NULL AND github_bot IS NULL)
        OR (github_mode IS NOT NULL AND github_mode IN ('webhook','outbound','suspended')
            AND github_installation IS NOT NULL AND github_installation > 0
            AND github_org IS NOT NULL AND github_org > 0 AND github_name IS NOT NULL
            AND github_name ~ '^[a-zA-Z0-9-]{1,39}/[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$'
            AND (github_team IS NULL OR github_team ~ '^[a-zA-Z0-9_-]{1,100}$')
            AND (github_bot IS NULL OR github_bot > 0)));
ALTER TABLE grants
    ADD COLUMN github_id bigint CHECK (github_id > 0),
    ADD COLUMN github_login text,
    ADD COLUMN denied boolean NOT NULL DEFAULT false,
    ADD UNIQUE(repository, github_id);
-- A delete/regrant or edit/revert cannot revive an in-flight authorization.
CREATE SEQUENCE config_version;
ALTER TABLE repositories ADD COLUMN version bigint NOT NULL DEFAULT nextval('config_version');
ALTER TABLE grants ADD COLUMN version bigint NOT NULL DEFAULT nextval('config_version');
CREATE FUNCTION bump_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.version := nextval('kci.config_version');
    RETURN NEW;
END $$;
CREATE TRIGGER repository_version BEFORE UPDATE ON repositories FOR EACH ROW EXECUTE FUNCTION bump_version();
CREATE TRIGGER grant_version BEFORE UPDATE ON grants FOR EACH ROW EXECUTE FUNCTION bump_version();
ALTER TABLE runs ADD COLUMN github jsonb;

-- Discovery is advisory. No grant, run or job references the polling cursor.
CREATE TABLE github_poll (
    repository bigint PRIMARY KEY REFERENCES repositories ON DELETE CASCADE,
    version bigint NOT NULL,
    revision text NOT NULL DEFAULT '',
    etag text NOT NULL DEFAULT '',
    retry timestamptz NOT NULL
);
GRANT SELECT, INSERT, UPDATE ON github_poll TO kci_controller;

-- Keep only signed intent metadata and a body digest, never the raw event.
CREATE TABLE github_receipts (
    digest bytea PRIMARY KEY,
    accepted boolean NOT NULL
);
GRANT SELECT, INSERT ON github_receipts TO kci_controller;
CREATE TABLE github_deliveries (
    delivery text PRIMARY KEY,
    digest bytea NOT NULL UNIQUE REFERENCES github_receipts,
    repository bigint NOT NULL REFERENCES repositories,
    proof jsonb NOT NULL,
    received timestamptz NOT NULL DEFAULT clock_timestamp(),
    retry timestamptz NOT NULL DEFAULT clock_timestamp(),
    resolved boolean NOT NULL DEFAULT false,
    run_id bigint REFERENCES runs
);
CREATE INDEX pending_delivery ON github_deliveries(retry) WHERE NOT resolved;
ALTER TABLE publications
    ADD COLUMN external_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD COLUMN retry timestamptz NOT NULL DEFAULT clock_timestamp(),
    ADD COLUMN attempted boolean NOT NULL DEFAULT false,
    ADD COLUMN check_id bigint UNIQUE CHECK (check_id > 0);
GRANT UPDATE(retry,attempted,check_id) ON publications TO kci_controller;
GRANT SELECT, INSERT, UPDATE(retry,resolved,run_id) ON github_deliveries TO kci_controller;
COMMIT;
