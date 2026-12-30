package controller

import (
	"context"
	"database/sql"
	"errors"
)

// Simulate advances at most one check. It never runs the command in the plan.
func Simulate(ctx context.Context, db *sql.DB, instance string) error {
	s := service{db, instance}
	l, err := s.claim(ctx, "simulator")
	if err == nil {
		if err = s.advance(ctx, l, "running"); err != nil {
			return err
		}
		if err = s.advance(ctx, l, "passed"); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Simulate publication separately from completion. A failed transaction
	// leaves the intent pending without opening the run for another attempt.
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `WITH ready AS (
		SELECT p.run_id FROM publications p JOIN runs r ON r.id=p.run_id, installation i
		WHERE i.name=$1 AND NOT i.paused AND p.sent IS NULL AND r.status IN ('passed','failed','cancelled')
		ORDER BY p.run_id LIMIT 1 FOR UPDATE OF p SKIP LOCKED
	), sent AS (
		UPDATE publications p SET sent=clock_timestamp() FROM ready
		WHERE p.run_id=ready.run_id AND p.sent IS NULL RETURNING p.run_id
	) INSERT INTO audit(actor,event,run_id) SELECT 'controller:publisher','published:simulated',run_id FROM sent`, instance)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Share the installation lock with other requests and simulations. Migrations
// define the matching exclusive lock for grant, policy and pause changes.
func (s service) begin(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(7101)`); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

type lease struct {
	Run     int64
	Job     string
	Attempt int64
	Worker  string
}

// Process checks serially in the approved plan's topological order.
func (s service) claim(ctx context.Context, worker string) (lease, error) {
	l := lease{Worker: worker}
	tx, err := s.begin(ctx)
	if err != nil {
		return lease{}, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT r.id, j.name FROM runs r
		JOIN LATERAL (SELECT name,status,expires FROM jobs WHERE run_id=r.id AND status<>'passed' ORDER BY position LIMIT 1) j ON true
		JOIN repositories p ON p.id=r.repository AND p.policy=r.policy AND p.revision=r.revision AND p.ref=r.ref
		JOIN grants g ON g.repository=r.repository AND g.actor=r.actor, installation i
		WHERE i.name=$1 AND NOT i.paused AND g.expires>clock_timestamp()
		AND r.status IN ('queued','running') AND (j.status='queued' OR j.expires<=clock_timestamp())
		ORDER BY r.id LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, s.instance).Scan(&l.Run, &l.Job)
	if err != nil {
		return lease{}, err
	}
	// Simulations own no external resources; the locked row is the entire lease.
	// A real worker would need confirmed cleanup before reassignment.
	_, err = tx.ExecContext(ctx, `INSERT INTO audit(actor,event,run_id,job,attempt)
		SELECT 'controller:reaper','expired',run_id,name,attempt FROM jobs
		WHERE run_id=$1 AND name=$2 AND expires<=clock_timestamp()`, l.Run, l.Job)
	if err != nil {
		return lease{}, err
	}
	err = tx.QueryRowContext(ctx, `UPDATE jobs SET status='leased',worker=$3,attempt=attempt+1,
		expires=clock_timestamp()+interval '2 minutes' WHERE run_id=$1 AND name=$2
		AND (status='queued' OR expires<=clock_timestamp())
		RETURNING attempt`, l.Run, l.Job, worker).Scan(&l.Attempt)
	if err != nil {
		return lease{}, err
	}
	if err = l.record(ctx, tx, "leased"); err != nil {
		return lease{}, err
	}
	return l, tx.Commit()
}

func (s service) advance(ctx context.Context, l lease, next string) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Take the run lock first, as claim and cancellation do. Recheck both
	// authorization and the database clock before accepting any transition.
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT r.id FROM runs r
		JOIN repositories p ON p.id=r.repository AND p.policy=r.policy AND p.revision=r.revision AND p.ref=r.ref
		JOIN grants g ON g.repository=r.repository AND g.actor=r.actor, installation i
		WHERE i.name=$1 AND NOT i.paused AND g.expires>clock_timestamp() AND r.id=$2
		AND r.status IN ('queued','running') FOR UPDATE OF r`, s.instance, l.Run).Scan(&id)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `UPDATE jobs SET status=$5,
		expires=CASE WHEN $5='running' THEN expires END
		WHERE run_id=$1 AND name=$2 AND attempt=$3 AND worker=$4 AND expires>clock_timestamp()
		AND ((status='leased' AND $5='running') OR (status='running' AND $5 IN ('passed','failed')))
		RETURNING run_id`, l.Run, l.Job, l.Attempt, l.Worker, next).Scan(&id)
	if err != nil {
		return err
	}
	if err = l.record(ctx, tx, next); err != nil {
		return err
	}
	if next == "failed" {
		if _, err = tx.ExecContext(ctx, `UPDATE jobs SET status='blocked' WHERE run_id=$1 AND status='queued'`, l.Run); err != nil {
			return err
		}
	}
	// Compare against the frozen plan, not just the jobs that happen to exist.
	var status string
	err = tx.QueryRowContext(ctx, `UPDATE runs r SET status=CASE
		WHEN $2='failed' THEN 'failed'
		WHEN $2='passed' AND jsonb_array_length(plan->'checks')>0 AND NOT EXISTS (
			SELECT 1 FROM jsonb_array_elements(plan->'checks') c
			LEFT JOIN jobs j ON j.run_id=r.id AND j.name=c->>'id'
			WHERE j.status IS DISTINCT FROM 'passed') THEN 'passed'
		ELSE 'running' END WHERE id=$1 RETURNING status`, l.Run, next).Scan(&status)
	if err != nil {
		return err
	}
	if status != "running" {
		if err = l.record(ctx, tx, "verdict:"+status); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (l lease) record(ctx context.Context, tx *sql.Tx, event string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO audit(actor,event,run_id,job,attempt) VALUES ($1,$2,$3,$4,$5)`, "worker:"+l.Worker, event, l.Run, l.Job, l.Attempt)
	return err
}
