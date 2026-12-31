// Package controller schedules simulations without loading or executing a checkout.
package controller

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kyaulabs/kci/internal/plan"
)

var (
	actorName  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	requestKey = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

type run struct {
	Version     int        `json:"schema_version"`
	Simulated   bool       `json:"simulated"`
	ID          int64      `json:"run_id,omitempty"`
	Status      string     `json:"status"`
	Publication string     `json:"publication,omitempty"`
	Revision    string     `json:"revision"`
	Digest      string     `json:"plan_digest"`
	Ref         string     `json:"ref,omitempty"`
	Plan        *plan.Plan `json:"plan,omitempty"`
}

type service struct {
	db       *sql.DB
	instance string
	app      *GitHub
}

// Only an operator can select a revision or supply a configuration.
type subject struct {
	repo, policy                 int64
	actor, ref, sha, config      string
	mode, name, team             string
	installation, org, user, bot int64
	grantVersion, repoVersion    int64
	sandboxApp                   int64
}

func (s service) handler() http.Handler {
	mux := http.NewServeMux()
	if s.app != nil && s.app.sandbox() == 0 && len(s.app.WebhookSecret) >= 32 {
		mux.Handle("POST /v1/github/webhook", &webhook{service: s})
	}
	mux.HandleFunc("GET /v1/repositories/{repository}/plan", s.handle)
	mux.HandleFunc("POST /v1/repositories/{repository}/runs", s.handle)
	mux.HandleFunc("GET /v1/repositories/{repository}/runs/{run}", s.handle)
	mux.HandleFunc("POST /v1/repositories/{repository}/runs/{run}/cancel", s.handle)
	mux.HandleFunc("GET /v1/repositories/{repository}/runs/{run}/logs", s.handle)
	mux.HandleFunc("GET /v1/repositories/{repository}/runs/{run}/artifacts", s.handle)
	return mux
}

func principal(r *http.Request, instance string) string {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		return ""
	}
	leaf := r.TLS.VerifiedChains[0][0]
	now := time.Now()
	if len(leaf.URIs) != 1 || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) || leaf.NotAfter.Sub(leaf.NotBefore) > 24*time.Hour {
		return ""
	}
	name, ok := strings.CutPrefix(leaf.URIs[0].String(), "spiffe://"+instance+"/actor/")
	if !ok || !actorName.MatchString(name) {
		return ""
	}
	return name
}

func (s service) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Request-ID", rand.Text())
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	result, code, err := s.route(ctx, r)
	if err != nil {
		http.Error(w, "controller unavailable", http.StatusServiceUnavailable)
		return
	}
	if code >= 400 {
		http.Error(w, http.StatusText(code), code)
		return
	}
	result.Version, result.Simulated = 1, true
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(result)
}

func (s service) route(ctx context.Context, r *http.Request) (run, int, error) {
	repo, err := strconv.ParseInt(r.PathValue("repository"), 10, 64)
	if err != nil || repo <= 0 {
		return run{}, http.StatusBadRequest, nil
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return run{}, 0, err
	}
	defer tx.Rollback()
	a, err := s.subject(ctx, tx, repo, principal(r, s.instance), 0)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, tx)
	}
	if err != nil {
		return run{}, 0, err
	}
	if r.ContentLength != 0 || r.URL.RawQuery != "" {
		return run{}, http.StatusBadRequest, nil
	}
	if raw := r.PathValue("run"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		// Simulations never expose logs or artifacts.
		if err != nil || id <= 0 || strings.HasSuffix(r.Pattern, "/logs") || strings.HasSuffix(r.Pattern, "/artifacts") {
			return a.deny(ctx, tx)
		}
		return a.lookup(ctx, tx, id, r.Method == http.MethodPost)
	}
	p, err := plan.Parse([]byte(a.config))
	if err != nil {
		return run{}, 0, err
	}
	if r.Method != http.MethodPost {
		return run{Status: "planned", Revision: a.sha, Digest: p.Digest, Ref: a.ref, Plan: p}, http.StatusOK, nil
	}
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || !requestKey.MatchString(key) || len(r.Header.Values("Kci-Revision")) != 1 {
		return run{}, http.StatusBadRequest, nil
	}
	if r.Header.Get("Kci-Revision") != a.sha {
		return run{}, http.StatusConflict, nil
	}
	switch a.mode {
	case "":
		return a.submit(ctx, tx, key, p, nil)
	case "outbound":
		if s.app == nil {
			return run{}, 0, errUnavailable
		}
		tx.Rollback()
		proof := proof{App: s.app.AppID, User: a.user, Installation: a.installation, Trigger: "outbound", Sandbox: s.app.sandbox() != 0}
		return s.admit(ctx, a, key, p, proof)
	default:
		return a.deny(ctx, tx)
	}
}

func (s service) subject(ctx context.Context, tx *sql.Tx, repo int64, actor string, user int64) (subject, error) {
	a := subject{repo: repo, actor: actor}
	err := tx.QueryRowContext(ctx, `SELECT g.actor,ref,revision,policy,config,coalesce(github_mode,''),
		coalesce(github_name,''),coalesce(github_team,''),coalesce(github_installation,0),
		coalesce(github_org,0),coalesce(github_id,0),coalesce(github_bot,0),g.version,r.version
		FROM repositories r JOIN grants g ON g.repository=r.id
		WHERE r.instance=$1 AND r.id=$2 AND (($4::bigint=0 AND g.actor=$3) OR g.github_id=$4)
		AND (github_mode IS NULL OR (github_mode<>'suspended' AND g.github_id IS NOT NULL))
		AND NOT g.denied AND g.expires>clock_timestamp()`, s.instance, repo, actor, user).Scan(
		&a.actor, &a.ref, &a.sha, &a.policy, &a.config, &a.mode, &a.name, &a.team, &a.installation, &a.org, &a.user, &a.bot, &a.grantVersion, &a.repoVersion)
	if err == nil && s.app.sandbox() != 0 {
		if !s.app.permits(a) || s.app.AppID <= 0 {
			return a, sql.ErrNoRows
		}
		a.sandboxApp = s.app.AppID
	}
	return a, err
}

// Never hold the installation lock across a provider request. Re-read the
// versioned grant and source under the lock before committing any work.
func (s service) admit(ctx context.Context, a subject, key string, p *plan.Plan, proof proof) (run, int, error) {
	decision := s.app.verify(ctx, a, proof)
	if decision != nil && !errors.Is(decision, errDenied) {
		return run{}, 0, decision
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return run{}, 0, err
	}
	defer tx.Rollback()
	current, err := s.subject(ctx, tx, a.repo, a.actor, 0)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return run{}, 0, err
	}
	if decision != nil || err != nil || current != a {
		return a.deny(ctx, tx)
	}
	if proof.Trigger == "pull_request" {
		var id int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM runs WHERE id=$1 AND actor=$2 AND repository=$3 AND status<>'cancelled' FOR UPDATE`, proof.Push, a.actor, a.repo).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return a.deny(ctx, tx)
		}
		if err != nil {
			return run{}, 0, err
		}
	}
	proof.GrantVersion, proof.RepoVersion = a.grantVersion, a.repoVersion
	return a.submit(ctx, tx, key, p, &proof)
}

func (a subject) deny(ctx context.Context, tx *sql.Tx) (run, int, error) {
	if a.actor == "" {
		a.actor = "unverified:"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit(actor,repository,event) VALUES ($1,$2,'denied')`, a.actor, a.repo); err != nil {
		return run{}, 0, err
	}
	return run{}, http.StatusForbidden, tx.Commit()
}

func (a subject) lookup(ctx context.Context, tx *sql.Tx, id int64, cancel bool) (run, int, error) {
	var result run
	query := `SELECT id,status,revision,plan->>'digest',CASE WHEN github IS NULL THEN ''
		WHEN status='cancelled' THEN 'withheld' WHEN p.sent IS NULL THEN 'pending' ELSE 'simulated' END
		FROM runs r JOIN publications p ON p.run_id=r.id WHERE id=$1 AND repository=$2 AND actor=$3
		AND (($4::bigint=0 AND coalesce(github->>'sandbox','false')='false')
			OR (github->>'sandbox'='true' AND github->>'app_id'=$4::bigint::text AND github->>'user_id'=$5::bigint::text))`
	if cancel {
		query += " FOR UPDATE OF r"
	}
	err := tx.QueryRowContext(ctx, query, id, a.repo, a.actor, a.sandboxApp, a.user).Scan(&result.ID, &result.Status, &result.Revision, &result.Digest, &result.Publication)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, tx)
	}
	if err != nil || !cancel || (result.Status != "queued" && result.Status != "running") {
		return result, http.StatusOK, err
	}
	if err = a.cancel(ctx, tx, id, "cancelled"); err != nil {
		return run{}, 0, err
	}
	result.Status = "cancelled"
	if result.Publication != "" {
		result.Publication = "withheld"
	}
	return result, http.StatusOK, tx.Commit()
}

func (a subject) cancel(ctx context.Context, tx *sql.Tx, id int64, event string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status='cancelled',expires=NULL WHERE run_id=$1 AND status IN ('queued','leased','running')`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelled' WHERE id=$1`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit(actor,repository,run_id,event) VALUES ($1,$2,$3,$4)`, a.actor, a.repo, id, event)
	return err
}

func (a subject) submit(ctx context.Context, tx *sql.Tx, key string, p *plan.Plan, proof *proof) (run, int, error) {
	var github any
	if proof != nil {
		doc, err := json.Marshal(proof)
		if err != nil {
			return run{}, 0, err
		}
		github = string(doc)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return run{}, 0, err
	}
	var result run
	err = tx.QueryRowContext(ctx, `INSERT INTO runs(repository,actor,request_key,ref,revision,policy,plan,github)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING RETURNING id,status,revision,plan->>'digest'`,
		a.repo, a.actor, key, a.ref, a.sha, a.policy, string(data), github).Scan(&result.ID, &result.Status, &result.Revision, &result.Digest)
	if errors.Is(err, sql.ErrNoRows) {
		// A second READ COMMITTED statement sees the concurrent winner. A key
		// may only identify one subject, even after an operator policy change.
		err = tx.QueryRowContext(ctx, `SELECT id,status,revision,plan->>'digest' FROM runs
			WHERE repository=$1 AND actor=$2 AND request_key=$3 AND ref=$4 AND revision=$5 AND policy=$6 AND plan->>'digest'=$7 AND github IS NOT DISTINCT FROM $8::jsonb`,
			a.repo, a.actor, key, a.ref, a.sha, a.policy, p.Digest, github).Scan(&result.ID, &result.Status, &result.Revision, &result.Digest)
		if errors.Is(err, sql.ErrNoRows) {
			return run{}, http.StatusConflict, nil
		}
		return result, http.StatusAccepted, err
	}
	if err != nil {
		return run{}, 0, err
	}
	for pos, check := range p.Checks {
		if _, err = tx.ExecContext(ctx, `INSERT INTO jobs(run_id,position,name) VALUES ($1,$2,$3)`, result.ID, pos, check.ID); err != nil {
			return run{}, 0, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit(actor,event,repository,run_id) VALUES ($1,'submitted',$2,$3)`, a.actor, a.repo, result.ID); err != nil {
		return run{}, 0, err
	}
	return result, http.StatusAccepted, tx.Commit()
}
