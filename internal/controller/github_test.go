//go:build integration

package controller

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func enrolled(t *testing.T, mode string) (cluster, *sql.DB) {
	t.Helper()
	c := database(t)
	c.install()
	c.enroll()
	c.exec(`UPDATE installation SET github_installation=12,github_org=71`)
	c.exec(`UPDATE repositories SET github_installation=12,github_org=71,github_name='example/clockwork',github_mode=$1,github_bot=88`, mode)
	c.exec(`UPDATE grants SET github_id=21,github_login='alice'`)
	return c, c.connect(true)
}

// The only GitHub transport in these tests is an in-process REST fixture.
type apiFixture struct {
	t           *testing.T
	responses   map[string]string
	calls       int
	checks      int
	writers     int
	trigger     string
	lost        bool
	conditional bool
}

const apiRepo = "/repos/example/clockwork"

func provider(t *testing.T) *apiFixture {
	return &apiFixture{t: t, trigger: "outbound", responses: map[string]string{
		"/app/installations/12": `{"id":12,"app_id":9,"account":{"id":71,"type":"Organization"},"repository_selection":"selected","suspended_at":null}`,
		apiRepo:                 `{"id":42,"full_name":"example/clockwork","owner":{"id":71},"fork":false,"archived":false,"disabled":false}`,
		"/user/21":              `{"id":21,"login":"renamed","type":"User"}`,
		apiRepo + "/collaborators/renamed/permission":      `{"permission":"write","user":{"id":21,"login":"renamed"}}`,
		"/orgs/example/teams/builders/memberships/renamed": `{"state":"active"}`,
		apiRepo + "/git/ref/heads/main":                    `{"ref":"refs/heads/main","object":{"type":"commit","sha":"` + revision + `"}}`,
	}}
}

func (f *apiFixture) app() *GitHub {
	return &GitHub{AppID: 9, JWT: func() (string, error) { return "fixture-app", nil }, Transport: f}
}

func (f *apiFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	w := httptest.NewRecorder()
	path := r.URL.Path
	credential := "fixture-installation"
	if strings.HasPrefix(path, "/app/") {
		credential = "fixture-app"
	}
	if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer "+credential {
		f.t.Fatal("wrong destination or authentication scope")
	}
	if r.Body != nil {
		defer r.Body.Close()
	}
	switch {
	case path == "/app/installations/12/access_tokens" && r.Method == "POST":
		var scope struct {
			Repos       []int64           `json:"repository_ids"`
			Permissions map[string]string `json:"permissions"`
		}
		if json.NewDecoder(r.Body).Decode(&scope) != nil || len(scope.Repos) != 1 || scope.Repos[0] != 42 || len(scope.Permissions) == 0 {
			f.t.Fatal("unscoped token exchange")
		}
		for permission, level := range scope.Permissions {
			switch permission {
			case "checks":
				f.writers++
				if level != "write" || len(scope.Permissions) != 1 {
					f.t.Fatal("mixed check writer with read access")
				}
			case "contents", "members", "pull_requests", "metadata":
				if level != "read" {
					f.t.Fatal("requested write access")
				}
			default:
				f.t.Fatal("unexpected installation permission")
			}
		}
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"token":"fixture-installation","expires_at":%q}`, time.Now().UTC().Add(time.Hour).Format(time.RFC3339))
	case path == apiRepo+"/check-runs" && r.Method == "POST":
		var check map[string]any
		if err := json.NewDecoder(r.Body).Decode(&check); err != nil {
			f.t.Fatal(err)
		}
		if len(check) != 5 || check["head_sha"] != revision || check["status"] != "completed" || check["conclusion"] != "action_required" || check["name"] != "k|CI / simulation / "+f.trigger || check["external_id"] == nil {
			f.t.Fatalf("unexpected check: %+v", check)
		}
		f.checks++
		check["id"] = 123
		check["app"] = map[string]int{"id": 9}
		data, _ := json.Marshal(check)
		f.responses[apiRepo+"/commits/"+revision+"/check-runs"] = `{"total_count":1,"check_runs":[` + string(data) + `]}`
		if f.lost {
			return nil, errors.New("simulated connection loss")
		}
		w.WriteHeader(201)
		w.Write(data)
	case r.Method == "GET":
		if path == apiRepo+"/git/ref/heads/main" {
			w.Header().Set("ETag", `"revision-one"`)
			if r.Header.Get("If-None-Match") == `"revision-one"` {
				f.conditional = true
				w.WriteHeader(304)
				break
			}
		}
		data, ok := f.responses[path]
		if !ok {
			f.t.Fatalf("unexpected GET %s", path)
		}
		if data == "" {
			w.WriteHeader(503)
		} else {
			w.WriteString(data)
		}
	default:
		f.t.Fatalf("unexpected %s %s", r.Method, path)
	}
	return w.Result(), nil
}

func TestDiscoveryIsNotAuthority(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	if err := Simulate(t.Context(), db, "example.test", api.app()); err != nil {
		t.Fatal(err)
	}
	if api.calls == 0 {
		t.Fatal("idle tick did not discover the enrolled outbound head")
	}
	c.count(1, `SELECT count(*) FROM github_poll WHERE revision='`+revision+`' AND retry>now()`)
	c.exec(`UPDATE github_poll SET retry=now()`)
	if err := Simulate(t.Context(), c.connect(true), "example.test", api.app()); err != nil {
		t.Fatal(err)
	}
	if !api.conditional {
		t.Fatal("poll lost its cursor on restart")
	}
	c.count(0, "SELECT count(*) FROM runs")
	api.responses[apiRepo+"/git/ref/heads/main"] = ""
	call(t, service{db, "example.test", api.app()}.handler(), request("POST", runs, "alice"), 503)
	c.count(0, "SELECT count(*) FROM jobs")
}

func TestOutboundIdentity(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	h := service{db, "example.test", api.app()}.handler()
	call(t, h, request("POST", runs, "alice"), 202)
	c.count(1, `SELECT count(*) FROM runs WHERE actor='alice' AND github->>'user_id'='21' AND github->>'trigger'='outbound'`)
	c.count(5, `SELECT count(*) FROM jobs`)
}

func TestTeamRevocation(t *testing.T) {
	c, db := enrolled(t, "outbound")
	c.exec(`UPDATE repositories SET github_team='builders'`)
	api := provider(t)
	s := service{db, "example.test", api.app()}
	h := s.handler()
	const membership = "/orgs/example/teams/builders/memberships/renamed"
	active := api.responses[membership]
	call(t, h, request("POST", runs, "alice"), 202)
	api.responses[membership] = `{"state":"pending"}`
	if _, err := s.claim(t.Context(), "sim"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoked user dispatched: %v", err)
	}
	c.count(1, `SELECT count(*) FROM runs WHERE status='cancelled'`)
	api.responses[membership] = active
	r := request("POST", runs, "alice")
	r.Header.Set("Idempotency-Key", "second")
	call(t, h, r, 202)
	l := claim(t, s, "sim")
	if err := s.advance(t.Context(), l, "running"); err != nil {
		t.Fatal(err)
	}
	api.responses[membership] = ""
	if err := s.advance(t.Context(), l, "passed"); err == nil {
		t.Fatal("accepted result during outage")
	}
	api.responses[membership] = `{"state":"pending"}`
	if err := s.advance(t.Context(), l, "passed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoked lease: %v", err)
	}
	c.count(10, `SELECT count(*) FROM jobs WHERE status='cancelled' AND expires IS NULL`)
	c.count(2, `SELECT count(*) FROM audit WHERE event='github:revoked'`)
}

func TestSimulationCheckReconciliation(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	s := service{db, "example.test", api.app()}
	call(t, s.handler(), request("POST", runs, "alice"), 202)
	for range 5 {
		complete(t, s, "passed")
	}
	api.lost = true
	api.responses[apiRepo+"/commits/"+revision+"/check-runs"] = `{"total_count":0,"check_runs":[]}`
	if err := Simulate(t.Context(), db, s.instance, s.app); err == nil {
		t.Fatal("lost check response was not reported")
	}
	c.count(1, `SELECT count(*) FROM publications WHERE sent IS NULL`)
	status := func(want string) {
		t.Helper()
		var got struct {
			Publication string `json:"publication"`
			Status      string `json:"status"`
		}
		if err := json.Unmarshal(call(t, s.handler(), request("GET", runs+"/1", "alice"), 200), &got); err != nil || got.Status != "passed" || got.Publication != want {
			t.Fatalf("verdict/publication: %+v, want passed/%s", got, want)
		}
	}
	status("pending")
	c.exec(`UPDATE publications SET retry=now()`)
	if err := Simulate(t.Context(), c.connect(true), s.instance, s.app); err != nil {
		t.Fatal(err)
	}
	status("simulated")
	c.count(1, `SELECT count(*) FROM publications WHERE sent IS NOT NULL AND check_id=123`)
	c.count(5, `SELECT count(*) FROM audit WHERE event='leased'`)
	if api.checks != 1 {
		t.Fatalf("posted %d checks", api.checks)
	}
}

func TestGitHubEligibility(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	h := service{db, "example.test", api.app()}.handler()
	for _, tc := range []struct {
		name, path, replace, with string
		code                      int
	}{
		{"provider offline", "/user/21", api.responses["/user/21"], "", 503},
		{"recycled login", apiRepo + "/collaborators/renamed/permission", `"id":21`, `"id":222`, 403},
		{"lost access", apiRepo + "/collaborators/renamed/permission", "write", "none", 403},
		{"unselected installation", "/app/installations/12", "selected", "all", 403},
		{"suspended app", "/app/installations/12", `null`, `"today"`, 403},
		{"wrong organization", apiRepo, `"id":71`, `"id":72`, 403},
		{"stale head", apiRepo + "/git/ref/heads/main", revision, baseSHA, 403},
		{"ambiguous reply", "/user/21", `"id":21`, `"id":1,"id":21`, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := api.responses[tc.path]
			defer func() { api.responses[tc.path] = old }()
			api.responses[tc.path] = strings.Replace(old, tc.replace, tc.with, 1)
			call(t, h, request("POST", runs, "alice"), tc.code)
		})
	}
	if _, err := c.admin.Exec(`INSERT INTO grants(repository,actor,expires,github_id) VALUES(42,'mallory',now()+interval '1 hour',21)`); err == nil {
		t.Fatal("duplicate mapping allowed")
	}
	c.exec(`UPDATE grants SET denied=true`)
	call(t, h, request("POST", runs, "alice"), 403)
	c.exec(`UPDATE grants SET denied=false`)
	c.exec(`UPDATE repositories SET github_mode='suspended'`)
	call(t, h, request("GET", "/v1/repositories/42/plan", "alice"), 403)
	c.count(0, "SELECT count(*) FROM jobs")
}

func TestGrantPreview(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	app := api.app()
	api.responses["/users/alice"] = `{"id":222,"login":"Alice","type":"User"}`
	id, login, err := app.ResolveLogin(t.Context(), db, "example.test", 42, "alice")
	if err != nil || id != 222 || login != "Alice" {
		t.Fatalf("resolved %s %d: %v", login, id, err)
	}
	if _, _, err := app.ResolveLogin(t.Context(), db, "example.test", 42, "../alice"); err == nil {
		t.Fatal("accepted invalid login")
	}
	c.count(1, `SELECT count(*) FROM grants WHERE github_id=21`)
	c.count(0, `SELECT count(*) FROM grants WHERE github_id=222`)
}

func TestOneOrganization(t *testing.T) {
	c, _ := enrolled(t, "outbound")
	if _, err := c.admin.Exec(`UPDATE repositories SET github_org=999,github_installation=33`); err == nil {
		t.Fatal("accepted a second organization")
	}
}

func TestEnrollmentRequiresGitHub(t *testing.T) {
	c, db := enrolled(t, "webhook")
	h := service{db, "example.test", nil}.handler()
	call(t, h, request("POST", runs, "alice"), 403)
	c.exec(`UPDATE repositories SET github_mode='outbound'`)
	call(t, h, request("POST", runs, "alice"), 503)
	c.exec(`UPDATE repositories SET github_mode='suspended'`)
	call(t, h, request("POST", runs, "alice"), 403)
	c.count(0, "SELECT count(*) FROM runs")
}
