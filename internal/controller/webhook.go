package controller

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kyaulabs/kci/internal/plan"
)

// Only the installation's mTLS relay can deliver an unmodified signed body.
type webhook struct {
	service
	mu    sync.Mutex
	until time.Time
	count int
}

func (h *webhook) limited() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if now := time.Now(); !now.Before(h.until) {
		h.count = 0
		h.until = now.Add(time.Minute)
	}
	h.count++
	return h.count > 60
}

func (h *webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if principal(r, h.instance) != "github-relay" {
		w.WriteHeader(403)
		return
	}
	if h.limited() {
		w.WriteHeader(429)
		return
	}
	for _, key := range []string{"Content-Type", "X-GitHub-Delivery", "X-GitHub-Event", "X-Hub-Signature-256"} {
		if len(r.Header.Values(key)) != 1 {
			w.WriteHeader(400)
			return
		}
	}
	id := r.Header.Get("X-GitHub-Delivery")
	if !requestKey.MatchString(id) || r.Header.Get("Content-Type") != "application/json" || r.URL.RawQuery != "" || len(r.Header.Values("Content-Encoding")) != 0 {
		w.WriteHeader(400)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	encoded, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
	sig, err := hex.DecodeString(encoded)
	mac := hmac.New(sha256.New, h.app.WebhookSecret)
	mac.Write(data)
	if !ok || err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		w.WriteHeader(403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	status, err := h.receive(ctx, id, r.Header.Get("X-GitHub-Event"), data)
	if err != nil {
		status = 503
	}
	w.WriteHeader(status)
}

type event struct {
	Installation account `json:"installation"`
	Repository   struct {
		ID    int64   `json:"id"`
		Name  string  `json:"full_name"`
		Owner account `json:"owner"`
		Fork  *bool   `json:"fork"`
	} `json:"repository"`
	Sender     account `json:"sender"`
	PusherType *string `json:"pusher_type"`
	Pusher     struct {
		Name string `json:"name"`
	} `json:"pusher"`
	Ref     string       `json:"ref"`
	After   string       `json:"after"`
	Deleted *bool        `json:"deleted"`
	Action  string       `json:"action"`
	Number  int64        `json:"number"`
	Pull    *pullRequest `json:"pull_request"`
}

type branch struct {
	Repo account `json:"repo"`
	Ref  string  `json:"ref"`
	SHA  string  `json:"sha"`
}

type pullRequest struct {
	Number int64   `json:"number"`
	State  string  `json:"state"`
	User   account `json:"user"`
	Head   branch  `json:"head"`
	Base   branch  `json:"base"`
}

func (pr pullRequest) matches(a subject, p proof) bool {
	return pr.Number > 0 && pr.Number == p.Number && pr.State == "open" && pr.User.Type == "Bot" && pr.User.ID == a.bot && a.bot > 0 &&
		pr.Head.Repo.ID == a.repo && "refs/heads/"+pr.Head.Ref == a.ref && pr.Head.SHA == a.sha &&
		pr.Base.Repo.ID == a.repo && pr.Base.SHA == p.Base && revisionID.MatchString(p.Base) && strings.Trim(p.Base, "0") != ""
}

// A bot is never a compute principal. Resolve the one still-authorized human
// push to this exact internal revision, not the author or PR creator.
func (s service) source(ctx context.Context, tx *sql.Tx, kind string, e event) (subject, proof, error) {
	user := e.Sender.ID
	p := proof{App: s.app.AppID, Installation: e.Installation.ID, Trigger: kind}
	if kind == "pull_request" {
		if e.Action != "opened" || e.Pull == nil || e.Sender.Type != "Bot" {
			return subject{repo: e.Repository.ID}, p, sql.ErrNoRows
		}
		err := tx.QueryRowContext(ctx, `SELECT min(g.github_id),min(r.id) FROM runs r
			JOIN repositories b ON b.id=r.repository JOIN grants g ON g.repository=r.repository AND g.actor=r.actor
			WHERE r.repository=$1 AND b.instance=$2 AND r.github->>'trigger'='push' AND r.status<>'cancelled'
			AND r.github->>'repo_version'=b.version::text AND r.github->>'grant_version'=g.version::text
			AND r.github->>'app_id'=$3::bigint::text AND r.revision=b.revision AND r.ref=b.ref HAVING count(*)=1`, e.Repository.ID, s.instance, p.App).Scan(&user, &p.Push)
		if err != nil {
			return subject{repo: e.Repository.ID}, p, err
		}
		p.Number, p.Base = e.Number, e.Pull.Base.SHA
	}
	a, err := s.subject(ctx, tx, e.Repository.ID, "", user)
	if err != nil {
		return a, p, err
	}
	if a.mode != "webhook" || p.Installation != a.installation || e.Repository.Owner.ID != a.org || e.Repository.Name != a.name || e.Repository.Fork == nil || *e.Repository.Fork {
		return a, p, sql.ErrNoRows
	}
	switch kind {
	case "push":
		if e.Action != "" || e.Pull != nil || e.Deleted == nil || *e.Deleted || e.Ref != a.ref || e.After != a.sha ||
			e.Sender.Type != "User" || !loginName.MatchString(e.Sender.Login) || e.Pusher.Name != e.Sender.Login ||
			(e.PusherType != nil && *e.PusherType != "user") {
			return a, p, sql.ErrNoRows
		}
	case "pull_request":
		if e.Sender.ID != a.bot || !e.Pull.matches(a, p) {
			return a, p, sql.ErrNoRows
		}
	default:
		return a, p, sql.ErrNoRows
	}
	p.User, p.GrantVersion, p.RepoVersion = a.user, a.grantVersion, a.repoVersion
	return a, p, nil
}

func (s service) receive(ctx context.Context, id, kind string, data []byte) (int, error) {
	var e event
	if json.Unmarshal(data, &e) != nil || e.Repository.ID <= 0 || e.Sender.ID <= 0 {
		return 400, nil
	}
	tx, err := s.begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	a, p, decision := s.source(ctx, tx, kind, e)
	if decision != nil && !errors.Is(decision, sql.ErrNoRows) {
		return 0, decision
	}
	// A denied signed body stays denied even if the grant is added later.
	digest := sha256.Sum256(data)
	_, err = tx.ExecContext(ctx, `INSERT INTO github_receipts(digest,accepted) VALUES ($1,$2) ON CONFLICT DO NOTHING`, digest[:], decision == nil)
	if err != nil {
		return 0, err
	}
	var accepted bool
	if err = tx.QueryRowContext(ctx, `SELECT accepted FROM github_receipts WHERE digest=$1`, digest[:]).Scan(&accepted); err != nil {
		return 0, err
	}
	if decision != nil || !accepted {
		a.actor = fmt.Sprintf("github:%d", e.Sender.ID)
		_, code, err := a.deny(ctx, tx)
		return code, err
	}
	doc, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO github_deliveries(delivery,digest,repository,proof)
		VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, digest[:], a.repo, string(doc))
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		var conflict bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM github_deliveries WHERE delivery=$1 AND digest<>$2)`, id, digest[:]).Scan(&conflict)
		if err != nil || conflict {
			return 409, err
		}
	}
	return 202, tx.Commit()
}

// Reserve one intent, not a database lock, while contacting GitHub. A crash
// after run creation is safe: its key is independent of the delivery header.
func (s service) consume(ctx context.Context) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	var repo int64
	var data []byte
	var stale bool
	err = tx.QueryRowContext(ctx, `WITH ready AS (
		SELECT delivery FROM github_deliveries,installation i WHERE i.name=$1 AND NOT i.paused
		AND NOT resolved AND retry<=clock_timestamp() ORDER BY retry LIMIT 1 FOR UPDATE OF github_deliveries SKIP LOCKED
	) UPDATE github_deliveries d SET retry=clock_timestamp()+interval '30 seconds' FROM ready
	WHERE d.delivery=ready.delivery RETURNING d.delivery,d.repository,d.proof,d.received<clock_timestamp()-interval '10 minutes'`, s.instance).Scan(&id, &repo, &data, &stale)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var p proof
	if err = json.Unmarshal(data, &p); err != nil {
		return err
	}
	a, err := s.subject(ctx, tx, repo, "", p.User)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if stale || err != nil || a.grantVersion != p.GrantVersion || a.repoVersion != p.RepoVersion {
		if _, err = tx.ExecContext(ctx, `UPDATE github_deliveries SET resolved=true WHERE delivery=$1`, id); err != nil {
			return err
		}
		_, _, err = a.deny(ctx, tx)
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	checks, err := plan.Parse([]byte(a.config))
	if err != nil {
		return err
	}
	key := fmt.Sprintf("github:%s:%s:%d:%d:%s", p.Trigger, a.sha, a.policy, p.Number, p.Base)
	result, _, err := s.admit(ctx, a, key, checks, p)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE github_deliveries SET resolved=true,run_id=NULLIF($2::bigint,0) WHERE delivery=$1 AND NOT resolved`, id, result.ID)
	return err
}
