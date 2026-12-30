BEGIN;
SET LOCAL search_path = kci;
-- Serialize backfill with writers: no gap between the snapshot and trigger.
LOCK TABLE runs IN SHARE ROW EXCLUSIVE MODE;
CREATE TABLE publications (
    run_id bigint PRIMARY KEY REFERENCES runs,
    sent timestamptz
);
INSERT INTO publications(run_id) SELECT id FROM runs;
CREATE FUNCTION enqueue() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO kci.publications(run_id) VALUES (NEW.id);
    RETURN NEW;
END $$;
CREATE TRIGGER enqueue_run AFTER INSERT ON runs FOR EACH ROW EXECUTE FUNCTION enqueue();
GRANT SELECT, INSERT, UPDATE(sent) ON publications TO kci_controller;
COMMIT;
