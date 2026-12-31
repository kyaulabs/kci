package controller

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"net/url"
)

type checkRun struct {
	ID         int64   `json:"id"`
	App        account `json:"app"`
	External   string  `json:"external_id"`
	Name       string  `json:"name"`
	Head       string  `json:"head_sha"`
	Status     string  `json:"status"`
	Conclusion string  `json:"conclusion"`
}

// PublishSimulation targets one completed sandbox run, never an arbitrary
// pending check. It does not claim work or poll for new revisions.
func PublishSimulation(ctx context.Context, db *sql.DB, instance string, app *GitHub, runID int64) error {
	if app.sandbox() <= 0 || runID <= 0 {
		return errDenied
	}
	return (service{db, instance, app}).publish(ctx, runID)
}

// A successful simulation must never satisfy a required check. Only send a
// non-passing simulation marker. Never send logs, principals or plan details.
func (s service) publish(ctx context.Context, runID int64) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, repo int64
	var actor, external string
	var data []byte
	var attempted bool
	err = tx.QueryRowContext(ctx, `WITH ready AS (
		SELECT r.id,r.repository,r.actor,r.github FROM publications p JOIN runs r ON r.id=p.run_id
		JOIN repositories b ON b.id=r.repository JOIN grants g ON g.repository=r.repository AND g.actor=r.actor, installation i
		WHERE i.name=$1 AND NOT i.paused AND p.sent IS NULL AND p.retry<=clock_timestamp()
		AND (($2::bigint=0 AND $3::bigint=0 AND coalesce(r.github->>'sandbox','false')='false')
			OR (r.id=$2 AND r.repository=$3 AND r.github->>'sandbox'='true' AND r.github->>'trigger'='outbound'
			    AND r.github->>'app_id'=$4::bigint::text AND b.github_mode='outbound'))
		AND r.status IN ('passed','failed') AND r.github->>'repo_version'=b.version::text
		AND r.github->>'grant_version'=g.version::text AND NOT g.denied AND g.expires>clock_timestamp()
		ORDER BY p.retry LIMIT 1 FOR UPDATE OF p SKIP LOCKED
	) UPDATE publications p SET retry=clock_timestamp()+interval '30 seconds' FROM ready WHERE p.run_id=ready.id
	RETURNING p.run_id,p.external_id::text,p.attempted,ready.repository,ready.actor,ready.github`, s.instance, runID, s.app.sandbox(), s.app.AppID).Scan(&id, &external, &attempted, &repo, &actor, &data)
	if err != nil {
		return err
	}
	a, err := s.subject(ctx, tx, repo, actor, 0)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	var p proof
	if err = json.Unmarshal(data, &p); err != nil {
		return err
	}
	if err = s.app.verify(ctx, a, p); err != nil {
		return err
	}
	token, err := s.app.token(ctx, a, map[string]string{"checks": "write"})
	if err != nil {
		return err
	}
	name := "k|CI / simulation / " + p.Trigger
	root := "/repos/" + a.name
	var check checkRun
	if attempted {
		// GitHub's external_id isn't a uniqueness constraint. After an ambiguous
		// write, reconcile by identity; absence is not proof it is safe to POST.
		var list struct {
			Checks []checkRun `json:"check_runs"`
		}
		path := fmt.Sprintf("%s/commits/%s/check-runs?filter=all&per_page=100&app_id=%d&check_name=%s", root, a.sha, p.App, url.QueryEscape(name))
		if err = s.app.api(ctx, token, path, nil, &list); err != nil {
			return err
		}
		for _, candidate := range list.Checks {
			if candidate.External == external {
				if check.ID != 0 {
					return errUnavailable
				}
				check = candidate
			}
		}
	} else {
		if err = s.reservePost(ctx, a, id); err != nil {
			return err
		}
		body := map[string]string{"external_id": external, "head_sha": a.sha, "name": name, "status": "completed", "conclusion": "action_required"}
		if err = s.app.api(ctx, token, root+"/check-runs", body, &check); err != nil {
			return err
		}
	}
	if check.ID <= 0 || check.App.ID != p.App || check.External != external || check.Head != a.sha || check.Name != name || check.Status != "completed" || check.Conclusion != "action_required" {
		return errUnavailable
	}
	_, err = s.db.ExecContext(ctx, `WITH sent AS (
		UPDATE publications SET sent=clock_timestamp(),check_id=$2 WHERE run_id=$1 AND sent IS NULL RETURNING run_id
	) INSERT INTO audit(actor,event,run_id) SELECT 'controller:publisher','published:github-simulation',run_id FROM sent`, id, check.ID)
	return err
}

func (s service) reservePost(ctx context.Context, a subject, id int64) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := s.subject(ctx, tx, a.repo, a.actor, 0)
	if err != nil {
		return err
	}
	if current != a {
		return errDenied
	}
	err = tx.QueryRowContext(ctx, `UPDATE publications SET attempted=true FROM installation i
		WHERE i.name=$1 AND NOT i.paused AND run_id=$2 AND sent IS NULL AND NOT attempted RETURNING run_id`, s.instance, id).Scan(&id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
