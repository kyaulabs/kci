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
	Version   int        `json:"schema_version"`
	Simulated bool       `json:"simulated"`
	ID        int64      `json:"run_id,omitempty"`
	Status    string     `json:"status"`
	Revision  string     `json:"revision"`
	Digest    string     `json:"plan_digest"`
	Ref       string     `json:"ref,omitempty"`
	Plan      *plan.Plan `json:"plan,omitempty"`
}

type service struct {
	db       *sql.DB
	instance string
}

// Only an operator can select a revision or supply a configuration.
type subject struct {
	repo, policy            int64
	actor, ref, sha, config string
}

func Handler(db *sql.DB, instance string) http.Handler {
	s := service{db, instance}
	mux := http.NewServeMux()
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
	a := subject{repo: repo, actor: principal(r, s.instance)}
	err = tx.QueryRowContext(ctx, `SELECT ref, revision, policy, config FROM repositories r
		JOIN grants g ON g.repository=r.id
		WHERE r.instance=$1 AND r.id=$2 AND g.actor=$3 AND g.expires>clock_timestamp()`,
		s.instance, repo, a.actor).Scan(&a.ref, &a.sha, &a.policy, &a.config)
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
	return a.submit(ctx, tx, key, p)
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
	query := `SELECT id,status,revision,plan->>'digest' FROM runs WHERE id=$1 AND repository=$2 AND actor=$3`
	if cancel {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query, id, a.repo, a.actor).Scan(&result.ID, &result.Status, &result.Revision, &result.Digest)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, tx)
	}
	if err != nil || !cancel || (result.Status != "queued" && result.Status != "running") {
		return result, http.StatusOK, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE jobs SET status='cancelled',expires=NULL WHERE run_id=$1 AND status IN ('queued','leased','running')`, id); err != nil {
		return run{}, 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled' WHERE id=$1`, id); err != nil {
		return run{}, 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit(actor,repository,run_id,event) VALUES ($1,$2,$3,'cancelled')`, a.actor, a.repo, id); err != nil {
		return run{}, 0, err
	}
	result.Status = "cancelled"
	return result, http.StatusOK, tx.Commit()
}

func (a subject) submit(ctx context.Context, tx *sql.Tx, key string, p *plan.Plan) (run, int, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return run{}, 0, err
	}
	var result run
	err = tx.QueryRowContext(ctx, `INSERT INTO runs(repository,actor,request_key,ref,revision,policy,plan)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING RETURNING id,status,revision,plan->>'digest'`,
		a.repo, a.actor, key, a.ref, a.sha, a.policy, string(data)).Scan(&result.ID, &result.Status, &result.Revision, &result.Digest)
	if errors.Is(err, sql.ErrNoRows) {
		// A second READ COMMITTED statement sees the concurrent winner. A key
		// may only identify one subject, even after an operator policy change.
		err = tx.QueryRowContext(ctx, `SELECT id,status,revision,plan->>'digest' FROM runs
			WHERE repository=$1 AND actor=$2 AND request_key=$3 AND ref=$4 AND revision=$5 AND policy=$6 AND plan->>'digest'=$7`,
			a.repo, a.actor, key, a.ref, a.sha, a.policy, p.Digest).Scan(&result.ID, &result.Status, &result.Revision, &result.Digest)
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
