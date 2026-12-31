package controller

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// GitHub uses a short-lived App JWT, never an App signing key. No implicit
// network transport: the simulation uses an in-process GitHub API fixture.
type GitHub struct {
	WebhookSecret []byte
	AppID         int64
	JWT           func() (string, error)
	Transport     http.RoundTripper
	// A nonzero repository selects the outbound-only sandbox, never webhooks.
	SandboxRepository int64
}

func (g *GitHub) sandbox() int64 {
	if g == nil {
		return 0
	}
	return g.SandboxRepository
}

func (g *GitHub) permits(a subject) bool {
	return g.sandbox() == 0 || (a.repo == g.SandboxRepository && a.mode == "outbound")
}

var (
	errUnavailable = errors.New("GitHub unavailable")
	errDenied      = errors.New("GitHub authorization denied")
	revisionID     = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	loginName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
)

// Pin the destination. RoundTrip never follows redirects or retries writes.
func (g *GitHub) api(ctx context.Context, auth, path string, body, out any) error {
	return g.request(ctx, auth, path, body, out, nil)
}

func (g *GitHub) request(ctx context.Context, auth, path string, body, out any, etag *string) error {
	method, status := http.MethodGet, http.StatusOK
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return errUnavailable
		}
		payload = bytes.NewReader(data)
		method, status = http.MethodPost, http.StatusCreated
	}
	r, err := http.NewRequestWithContext(ctx, method, "https://api.github.com"+path, payload)
	if err != nil || auth == "" {
		return errUnavailable
	}
	r.Header.Set("Authorization", "Bearer "+auth)
	r.Header.Set("Accept", "application/vnd.github+json")
	r.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if etag != nil && *etag != "" {
		r.Header.Set("If-None-Match", *etag)
	}
	resp, err := g.Transport.RoundTrip(r)
	if err != nil {
		return errUnavailable
	}
	defer resp.Body.Close()
	if etag != nil && *etag != "" && resp.StatusCode == http.StatusNotModified {
		return errUnchanged
	}
	if resp.StatusCode == http.StatusNotFound {
		return errDenied
	}
	if resp.StatusCode != status {
		return errUnavailable
	}
	if etag != nil {
		*etag = resp.Header.Get("ETag")
		if len(*etag) > 256 || strings.ContainsAny(*etag, "\r\n") {
			return errUnavailable
		}
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, out) != nil {
		return errUnavailable
	}
	return nil
}

type account struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

// ResolveLogin previews a numeric identity for a trusted operator. The
// controller never writes grants or exposes this as a developer route.
func (g *GitHub) ResolveLogin(ctx context.Context, db *sql.DB, instance string, repo int64, login string) (int64, string, error) {
	if !loginName.MatchString(login) {
		return 0, "", errDenied
	}
	a := subject{repo: repo}
	err := db.QueryRowContext(ctx, `SELECT github_org,github_installation,github_mode FROM repositories WHERE id=$1 AND instance=$2
		AND github_mode IN ('webhook','outbound')`, repo, instance).Scan(&a.org, &a.installation, &a.mode)
	if err != nil {
		return 0, "", err
	}
	token, err := g.token(ctx, a, map[string]string{"metadata": "read"})
	if err != nil {
		return 0, "", err
	}
	var user account
	if err = g.api(ctx, token, "/users/"+login, nil, &user); err != nil {
		return 0, "", err
	}
	if user.ID <= 0 || user.Type != "User" || !loginName.MatchString(user.Login) || !strings.EqualFold(user.Login, login) {
		return 0, "", errDenied
	}
	return user.ID, user.Login, nil
}

type proof struct {
	Sandbox      bool   `json:"sandbox,omitempty"`
	GrantVersion int64  `json:"grant_version"`
	RepoVersion  int64  `json:"repo_version"`
	App          int64  `json:"app_id"`
	User         int64  `json:"user_id"`
	Installation int64  `json:"installation"`
	Trigger      string `json:"trigger"`
	Push         int64  `json:"push,omitempty"`
	Number       int64  `json:"number,omitempty"`
	Base         string `json:"base,omitempty"`
}

func (g *GitHub) token(ctx context.Context, a subject, permissions map[string]string) (string, error) {
	if g == nil || g.AppID <= 0 || g.JWT == nil || g.Transport == nil {
		return "", errUnavailable
	}
	if !g.permits(a) {
		return "", errDenied
	}
	jwt, err := g.JWT()
	if err != nil {
		return "", errUnavailable
	}
	path := fmt.Sprintf("/app/installations/%d", a.installation)
	var info struct {
		ID        int64          `json:"id"`
		App       int64          `json:"app_id"`
		Account   account        `json:"account"`
		Selection string         `json:"repository_selection"`
		Suspended jsontext.Value `json:"suspended_at"`
	}
	if err = g.api(ctx, jwt, path, nil, &info); err != nil {
		return "", err
	}
	if info.ID != a.installation || info.App != g.AppID || info.Account.Type != "Organization" || info.Account.ID != a.org || info.Selection != "selected" || string(info.Suspended) != "null" {
		return "", errDenied
	}
	var grant struct {
		Token   string    `json:"token"`
		Expires time.Time `json:"expires_at"`
	}
	scope := map[string]any{"repository_ids": []int64{a.repo}, "permissions": permissions}
	if err = g.api(ctx, jwt, path+"/access_tokens", scope, &grant); err != nil {
		return "", err
	}
	if grant.Token == "" || !grant.Expires.After(time.Now()) || time.Until(grant.Expires) > 65*time.Minute {
		return "", errUnavailable
	}
	return grant.Token, nil
}

func (g *GitHub) verify(ctx context.Context, a subject, p proof) error {
	if g == nil {
		return errUnavailable
	}
	if p.Sandbox != (g.sandbox() != 0) || !g.permits(a) || a.user <= 0 || p.User != a.user || p.Installation != a.installation || p.App != g.AppID ||
		!(a.mode == "outbound" && p.Trigger == "outbound" || a.mode == "webhook" && (p.Trigger == "push" || p.Trigger == "pull_request")) {
		return errDenied
	}
	permissions := map[string]string{"contents": "read"}
	if a.team != "" {
		permissions["members"] = "read"
	}
	if p.Trigger == "pull_request" {
		permissions["pull_requests"] = "read"
	}
	token, err := g.token(ctx, a, permissions)
	if err != nil {
		return err
	}
	get := func(path string, out any) error { return g.api(ctx, token, path, nil, out) }
	root := "/repos/" + a.name
	if err = g.repository(ctx, a, token); err != nil {
		return err
	}
	// Resolve by stable ID on each decision. A login is only a locator.
	var user account
	if err = get(fmt.Sprintf("/user/%d", a.user), &user); err != nil {
		return err
	}
	if user.ID != a.user || user.Type != "User" || !loginName.MatchString(user.Login) {
		return errDenied
	}
	if a.team != "" {
		org, _, _ := strings.Cut(a.name, "/")
		var membership struct {
			State string `json:"state"`
		}
		if err = get("/orgs/"+org+"/teams/"+a.team+"/memberships/"+user.Login, &membership); err != nil {
			return err
		}
		if membership.State != "active" {
			return errDenied
		}
	}
	var access struct {
		Permission string  `json:"permission"`
		User       account `json:"user"`
	}
	if err = get(root+"/collaborators/"+user.Login+"/permission", &access); err != nil {
		return err
	}
	if access.User.ID != a.user || access.User.Login != user.Login {
		return errDenied
	}
	switch access.Permission {
	case "read", "write", "admin":
	default:
		return errDenied
	}
	if p.Trigger == "pull_request" {
		var pr pullRequest
		if err = get(fmt.Sprintf("%s/pulls/%d", root, p.Number), &pr); err != nil {
			return err
		}
		if !pr.matches(a, p) {
			return errDenied
		}
	}
	sha, err := g.head(ctx, a, token, nil)
	if err != nil {
		return err
	}
	if sha != a.sha {
		return errDenied
	}
	return nil
}

func (g *GitHub) repository(ctx context.Context, a subject, token string) error {
	var repo struct {
		ID       int64   `json:"id"`
		Name     string  `json:"full_name"`
		Owner    account `json:"owner"`
		Fork     *bool   `json:"fork"`
		Archived *bool   `json:"archived"`
		Disabled *bool   `json:"disabled"`
	}
	if err := g.api(ctx, token, "/repos/"+a.name, nil, &repo); err != nil {
		return err
	}
	if repo.ID != a.repo || repo.Name != a.name || repo.Owner.ID != a.org ||
		repo.Fork == nil || *repo.Fork || repo.Archived == nil || *repo.Archived || repo.Disabled == nil || *repo.Disabled {
		return errDenied
	}
	return nil
}

func (g *GitHub) head(ctx context.Context, a subject, token string, etag *string) (string, error) {
	var head struct {
		Ref    string `json:"ref"`
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}
	path := "/repos/" + a.name + "/git/ref/heads/" + url.PathEscape(strings.TrimPrefix(a.ref, "refs/heads/"))
	if err := g.request(ctx, token, path, nil, &head, etag); err != nil {
		return "", err
	}
	if head.Ref != a.ref || head.Object.Type != "commit" || !revisionID.MatchString(head.Object.SHA) || strings.Trim(head.Object.SHA, "0") == "" {
		return "", errDenied
	}
	return head.Object.SHA, nil
}
