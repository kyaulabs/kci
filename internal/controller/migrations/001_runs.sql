BEGIN;
CREATE SCHEMA kci;
SET LOCAL search_path = kci;

CREATE TABLE installation (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    name text NOT NULL UNIQUE,
    paused boolean NOT NULL DEFAULT true
);
CREATE TABLE repositories (
    id bigint PRIMARY KEY CHECK (id > 0),
    instance text NOT NULL REFERENCES installation(name),
    ref text NOT NULL CHECK (ref LIKE 'refs/heads/_%' AND length(ref) <= 255),
    revision text NOT NULL CHECK (revision ~ '^([0-9a-f]{40}|[0-9a-f]{64})$' AND revision !~ '^0+$'),
    policy bigint NOT NULL CHECK (policy > 0),
    config text NOT NULL CHECK (octet_length(config) BETWEEN 1 AND 16384)
);
CREATE TABLE grants (
    repository bigint REFERENCES repositories,
    actor text CHECK (actor ~ '^[a-z][a-z0-9-]{0,62}$'),
    expires timestamptz NOT NULL,
    PRIMARY KEY (repository, actor)
);
CREATE TABLE runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository bigint NOT NULL REFERENCES repositories,
    actor text NOT NULL,
    request_key text NOT NULL,
    ref text NOT NULL,
    revision text NOT NULL,
    policy bigint NOT NULL,
    plan jsonb NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','passed','failed','cancelled')),
    created timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (repository, actor, request_key)
);
CREATE TABLE jobs (
    run_id bigint REFERENCES runs,
    position integer NOT NULL,
    name text NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','leased','running','passed','failed','blocked','cancelled')),
    attempt bigint NOT NULL DEFAULT 0,
    worker text,
    expires timestamptz,
    PRIMARY KEY (run_id, name),
    UNIQUE (run_id, position),
    CHECK ((status IN ('leased','running')) = (expires IS NOT NULL))
);
CREATE TABLE audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    recorded timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor text NOT NULL,
    event text NOT NULL,
    repository bigint,
    run_id bigint REFERENCES runs,
    job text,
    attempt bigint,
    detail jsonb
);

-- Serialize administrative changes with in-flight controller transactions.
CREATE FUNCTION configuration_lock() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(7101);
    RETURN NULL;
END $$;
CREATE TRIGGER installation_lock BEFORE INSERT OR UPDATE OR DELETE ON installation
    FOR EACH STATEMENT EXECUTE FUNCTION configuration_lock();
CREATE TRIGGER repository_lock BEFORE INSERT OR UPDATE OR DELETE ON repositories
    FOR EACH STATEMENT EXECUTE FUNCTION configuration_lock();
CREATE TRIGGER grant_lock BEFORE INSERT OR UPDATE OR DELETE ON grants
    FOR EACH STATEMENT EXECUTE FUNCTION configuration_lock();

-- Only simulations have no external resources to reconcile. Preserve attempt
-- numbers so the next claim fences every pre-pause result, even after restore.
CREATE FUNCTION pause_simulations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    WITH stopped AS (
        UPDATE kci.jobs SET status='queued', expires=NULL, worker=NULL
        WHERE status IN ('leased','running') RETURNING run_id, name, attempt
    ) INSERT INTO kci.audit(actor,event,run_id,job,attempt)
        SELECT 'db:' || session_user, 'paused', run_id, name, attempt FROM stopped;
    RETURN NULL;
END $$;
CREATE TRIGGER pause AFTER UPDATE ON installation FOR EACH ROW
    WHEN (NEW.paused) EXECUTE FUNCTION pause_simulations();

-- Revocation is permanent for this work even if the same grant or policy
-- is installed again later. Serialize against claims through configuration_lock.
CREATE FUNCTION invalidate_runs() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    repo bigint;
    principal text;
BEGIN
    IF TG_TABLE_NAME = 'grants' THEN
        repo := OLD.repository;
        principal := OLD.actor;
    ELSE
        repo := OLD.id;
    END IF;
    WITH cancelled AS (
        UPDATE kci.runs SET status='cancelled'
        WHERE repository=repo AND (principal IS NULL OR actor=principal)
          AND status IN ('queued','running') RETURNING id
    ), stopped AS (
        UPDATE kci.jobs SET status='cancelled', expires=NULL
        WHERE run_id IN (SELECT id FROM cancelled) AND status IN ('queued','leased','running')
    ) INSERT INTO kci.audit(actor,event,repository,run_id)
        SELECT 'db:' || session_user, 'invalidated', repo, id FROM cancelled;
    RETURN NULL;
END $$;
CREATE TRIGGER revoke_runs AFTER UPDATE OR DELETE ON grants
    FOR EACH ROW EXECUTE FUNCTION invalidate_runs();
CREATE TRIGGER change_policy AFTER UPDATE ON repositories
    FOR EACH ROW EXECUTE FUNCTION invalidate_runs();

-- Record administrative changes separately from the runtime's run events.
CREATE FUNCTION record_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO kci.audit(actor, event, detail)
    VALUES ('db:' || session_user, TG_TABLE_NAME || ':' || TG_OP,
            jsonb_build_object('before', OLD, 'after', NEW));
    RETURN NULL;
END $$;
CREATE TRIGGER installation_audit AFTER INSERT OR UPDATE OR DELETE ON installation
    FOR EACH ROW EXECUTE FUNCTION record_change();
CREATE TRIGGER repository_audit AFTER INSERT OR UPDATE OR DELETE ON repositories
    FOR EACH ROW EXECUTE FUNCTION record_change();
CREATE TRIGGER grant_audit AFTER INSERT OR UPDATE OR DELETE ON grants
    FOR EACH ROW EXECUTE FUNCTION record_change();

GRANT USAGE ON SCHEMA kci TO kci_controller;
GRANT SELECT ON installation, repositories, grants, runs, jobs TO kci_controller;
GRANT INSERT ON runs, jobs, audit TO kci_controller;
GRANT UPDATE(status) ON runs TO kci_controller;
GRANT UPDATE(status, attempt, worker, expires) ON jobs TO kci_controller;
COMMIT;
