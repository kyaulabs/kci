//go:build integration

package controller

import (
	"crypto/rand"
	"testing"
)

func TestPublishOnlyNamedSandboxRun(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	app := api.app()
	app.SandboxRepository = 42
	s := service{db, "example.test", app}
	call(t, s.handler(), request("POST", runs, "alice"), 202)
	for range 5 {
		complete(t, s, "passed")
	}
	if err := PublishSimulation(t.Context(), db, s.instance, app, 2); err == nil || api.checks != 0 {
		t.Fatal("wrong run published")
	}
	c.count(1, `SELECT count(*) FROM publications WHERE NOT attempted`)
	const path = apiRepo + "/git/ref/heads/main"
	current := api.responses[path]
	api.responses[path] = `{"ref":"refs/heads/main","object":{"type":"commit","sha":"` + baseSHA + `"}}`
	if err := PublishSimulation(t.Context(), db, s.instance, app, 1); err == nil || api.writers != 0 {
		t.Fatal("stale run obtained Checks permission")
	}
	api.responses[path] = current
	c.exec(`UPDATE publications SET retry=now()`)
	if err := PublishSimulation(t.Context(), db, s.instance, app, 1); err != nil {
		t.Fatal(err)
	}
	if err := PublishSimulation(t.Context(), db, s.instance, app, 1); err == nil {
		t.Fatal("accepted already delivered run")
	}
	if api.checks != 1 {
		t.Fatalf("posted %d checks", api.checks)
	}
	c.count(1, `SELECT count(*) FROM publications WHERE attempted AND sent IS NOT NULL AND check_id=123`)
}

func TestSandboxPollBindsRepositoryID(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	api.responses[apiRepo] = `{"id":91,"full_name":"example/clockwork","owner":{"id":71},"fork":false,"archived":false,"disabled":false}`
	app := api.app()
	app.SandboxRepository = 42
	if err := Simulate(t.Context(), db, "example.test", app); err == nil {
		t.Fatal("recorded a revision for a recycled repository name")
	}
	c.count(0, `SELECT count(*) FROM github_poll WHERE revision<>''`)
	c.count(0, `SELECT count(*) FROM runs`)
}

func TestSandboxTickNeverPublishes(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	app := api.app()
	app.SandboxRepository = 42
	call(t, Server(db, "example.test", nil, app).Handler, request("POST", runs, "alice"), 202)
	for range 6 {
		if err := Simulate(t.Context(), db, "example.test", app); err != nil {
			t.Fatal(err)
		}
		if api.checks != 0 || api.writers != 0 {
			t.Fatal("ordinary sandbox tick requested a check writer")
		}
	}
	c.count(5, `SELECT count(*) FROM jobs WHERE status='passed'`)
	c.count(1, `SELECT count(*) FROM github_poll WHERE repository=42`)
	c.count(1, `SELECT count(*) FROM publications WHERE NOT attempted AND sent IS NULL`)
}

func TestSandboxCannotCancelFixtureRuns(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	fixture := Server(db, "example.test", nil, api.app()).Handler
	call(t, fixture, request("POST", runs, "alice"), 202)
	app := api.app()
	app.SandboxRepository = 42
	h := Server(db, "example.test", nil, app).Handler
	call(t, h, request("POST", runs+"/1/cancel", "alice"), 403)
	call(t, h, request("GET", runs+"/1", "alice"), 403)
	r := request("POST", runs, "alice")
	r.Header.Set("Idempotency-Key", "scoped")
	call(t, h, r, 202)
	call(t, fixture, request("POST", runs+"/2/cancel", "alice"), 403)
	if err := PublishSimulation(t.Context(), db, "example.test", app, 1); err == nil {
		t.Fatal("accepted a synthetic run")
	}
	c.count(2, `SELECT count(*) FROM runs WHERE status='queued'`)
	call(t, h, request("POST", runs+"/2/cancel", "alice"), 200)
}

func TestSandboxIgnoresUnrelatedWork(t *testing.T) {
	c, db := enrolled(t, "webhook")
	api := provider(t)
	relay := api.app()
	relay.WebhookSecret = []byte(rand.Text() + rand.Text())
	call(t, Server(db, "example.test", nil, relay).Handler, signed(relay, "push", "pending", push), 202)
	c.exec(`INSERT INTO repositories(id,instance,ref,revision,policy,config) SELECT 43,instance,ref,revision,policy,config FROM repositories WHERE id=42`)
	c.exec(`INSERT INTO grants(repository,actor,expires) VALUES(43,'alice',now()+interval '1 hour')`)
	call(t, Server(db, "example.test", nil, nil).Handler, request("POST", "/v1/repositories/43/runs", "alice"), 202)
	c.exec(`INSERT INTO repositories(id,instance,ref,revision,policy,config,github_installation,github_org,github_mode,github_name)
		SELECT 77,instance,ref,revision,policy,config,github_installation,github_org,'outbound','example/other' FROM repositories WHERE id=42`)
	app := api.app()
	app.SandboxRepository = 77
	c.exec(`INSERT INTO github_poll(repository,version,retry) SELECT 77,version,now()+interval '1 hour' FROM repositories WHERE id=77`)
	if err := Simulate(t.Context(), db, "example.test", app); err != nil {
		t.Fatal(err)
	}
	c.count(1, `SELECT count(*) FROM github_deliveries WHERE NOT resolved`)
	c.count(5, `SELECT count(*) FROM jobs WHERE status='queued' AND attempt=0`)
	if api.calls != 0 {
		t.Fatal("unrelated work reached provider")
	}
}

func TestOutboundSandboxScope(t *testing.T) {
	c, db := enrolled(t, "outbound")
	api := provider(t)
	app := api.app()
	app.SandboxRepository = 77
	h := Server(db, "example.test", nil, app).Handler
	call(t, h, request("POST", runs, "alice"), 403)
	call(t, h, request("GET", "/v1/repositories/42/plan", "alice"), 403)
	if api.calls != 0 {
		t.Fatal("off-scope submission reached GitHub")
	}
	c.count(0, "SELECT count(*) FROM jobs")

	app = api.app()
	app.SandboxRepository = 42
	app.WebhookSecret = []byte(rand.Text() + rand.Text())
	h = Server(db, "example.test", nil, app).Handler
	call(t, h, signed(app, "push", "sandbox", push), 404)
	call(t, h, request("POST", runs, "alice"), 202)
	c.count(1, `SELECT count(*) FROM runs WHERE github->>'sandbox'='true' AND github->>'trigger'='outbound'`)
	c.exec(`UPDATE repositories SET github_installation=NULL,github_org=NULL,github_name=NULL,github_mode=NULL,github_bot=NULL`)
	call(t, h, request("POST", runs, "alice"), 403)
}
