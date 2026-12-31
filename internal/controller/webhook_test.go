//go:build integration

package controller

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const envelope = `"installation":{"id":12},"repository":{"id":42,"full_name":"example/clockwork","owner":{"id":71},"fork":false}`
const push = `{` + envelope + `,"sender":{"type":"User","id":21,"login":"alice"},"pusher":{"name":"alice"},"ref":"refs/heads/main","after":"` + revision + `","deleted":false}`

func signed(app *GitHub, kind, id, body string) *http.Request {
	r := request("POST", "/v1/github/webhook", "github-relay")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-GitHub-Event", kind)
	r.Header.Set("X-GitHub-Delivery", id)
	mac := hmac.New(sha256.New, app.WebhookSecret)
	mac.Write([]byte(body))
	r.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
	r.Body = io.NopCloser(strings.NewReader(body))
	r.ContentLength = int64(len(body))
	return r
}

const baseSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const pull = `{"number":8,"state":"open","user":{"id":88,"type":"Bot"},"head":{"repo":{"id":42},"ref":"main","sha":"` + revision + `"},"base":{"repo":{"id":42},"ref":"stable","sha":"` + baseSHA + `"}}`
const opened = `{` + envelope + `,"action":"opened","number":8,"sender":{"id":88,"type":"Bot"},"pull_request":` + pull + `}`

func TestBotPullRequest(t *testing.T) {
	c, db := enrolled(t, "webhook")
	api := provider(t)
	api.responses[apiRepo+"/pulls/8"] = pull
	app := api.app()
	app.WebhookSecret = []byte(rand.Text() + rand.Text())
	s := service{db, "example.test", app}
	h := s.handler()
	beforePush := strings.ReplaceAll(opened, `"number":8`, `"number":7`)
	call(t, h, signed(app, "pull_request", "no-push", beforePush), 403)
	call(t, h, signed(app, "push", "source", push), 202)
	if err := s.consume(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(opened, `"head":{"repo":{"id":42`, `"head":{"repo":{"id":73`, 1), strings.Replace(opened, "opened", "synchronize", 1), strings.Replace(opened, "opened", "labeled", 1), strings.Replace(opened, `"id":88`, `"id":23`, 1), strings.Replace(opened, revision, baseSHA, 1)} {
		call(t, h, signed(app, "pull_request", "denied", bad), 403)
	}
	call(t, h, signed(app, "pull_request", "replayed", beforePush), 403)
	call(t, h, signed(app, "pull_request", "opened", opened), 202)
	if err := s.consume(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.count(1, `SELECT count(*) FROM runs WHERE actor='alice' AND github->>'trigger'='pull_request' AND github->>'number'='8' AND github->>'base'='`+baseSHA+`'`)
	c.count(10, `SELECT count(*) FROM jobs`)
	call(t, h, request("POST", runs+"/1/cancel", "alice"), 200)
	api.responses[apiRepo+"/pulls/8"] = strings.Replace(pull, revision, baseSHA, 1)
	if _, err := s.claim(t.Context(), "sim"); err == nil {
		t.Fatal("previous head authorized a new revision")
	}
	c.count(10, `SELECT count(*) FROM jobs WHERE status='cancelled'`)
}

func TestDeniedWebhook(t *testing.T) {
	c, db := enrolled(t, "webhook")
	api := provider(t)
	app := api.app()
	app.WebhookSecret = []byte(rand.Text() + rand.Text())
	h := service{db, "example.test", app}.handler()
	for _, kind := range []string{"issue_comment", "check_run", "check_suite", "pull_request_review", "pull_request_target", "workflow_dispatch", "repository_dispatch", "create", "release", "merge_group"} {
		call(t, h, signed(app, kind, "denied", push), 403)
	}
	bad := signed(app, "push", "bad", push)
	bad.Body = io.NopCloser(strings.NewReader(push + " "))
	call(t, h, bad, 403)
	bad = signed(app, "push", "bad", push)
	bad.Header.Add("X-Hub-Signature-256", "additional")
	call(t, h, bad, 400)
	call(t, h, signed(app, "push", "big", strings.Repeat("x", 1<<20+1)), 413)
	call(t, h, signed(app, "push", "duplicate", "{\"ref\":\"unrelated\","+push[1:]), 400)
	for _, replace := range [][2]string{{`"id":12`, `"id":13`}, {`"id":21`, `"id":999`}, {`"id":42`, `"id":43`}, {`"fork":false`, `"fork":true`}, {`"deleted":false`, `"deleted":true`}, {revision, baseSHA}, {"heads/main", "tags/main"}, {"User", "Bot"}, {`"name":"alice"`, `"name":"unknown"`}, {`"ref":`, `"pusher_type":"deploy_key","ref":`}} {
		call(t, h, signed(app, "push", "denied", strings.Replace(push, replace[0], replace[1], 1)), 403)
	}
	c.exec(`UPDATE repositories SET github_mode='outbound'`)
	call(t, h, signed(app, "push", "disabled", push), 403)
	if api.calls != 0 {
		t.Fatal("denied request reached provider")
	}
	c.count(0, "SELECT count(*) FROM github_deliveries")
	c.count(0, "SELECT count(*) FROM jobs")
	c.count(0, "SELECT count(*) FROM publications")
}

func TestDeniedPushCannotRevive(t *testing.T) {
	c, db := enrolled(t, "webhook")
	app := provider(t).app()
	app.WebhookSecret = []byte(rand.Text() + rand.Text())
	h := service{db, "example.test", app}.handler()
	c.exec(`UPDATE grants SET denied=true`)
	call(t, h, signed(app, "push", "denied", push), 403)
	c.exec(`UPDATE grants SET denied=false`)
	call(t, h, signed(app, "push", "replay", push), 403)
	if err := Simulate(t.Context(), db, "example.test", app); err != nil {
		t.Fatal(err)
	}
	c.count(0, "SELECT count(*) FROM jobs")
}

func TestSignedPush(t *testing.T) {
	c, db := enrolled(t, "webhook")
	api := provider(t)
	app := api.app()
	app.WebhookSecret = []byte(rand.Text() + rand.Text())
	h := Server(db, "example.test", nil, app).Handler
	for _, id := range []string{"first", "first", "retry"} {
		call(t, h, signed(app, "push", id, push), 202)
	}
	if api.calls != 0 {
		t.Fatal("acknowledgement waited for GitHub")
	}
	c.count(0, "SELECT count(*) FROM jobs")
	c.count(1, "SELECT count(*) FROM github_deliveries")
	call(t, h, signed(app, "push", "first", push+" "), 409)
	call(t, h, signed(app, "push", "new-envelope", push+" "), 202)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = c.connect(true)
	api.trigger = "push"
	for range 5 {
		if err := Simulate(t.Context(), db, "example.test", app); err != nil {
			t.Fatal(err)
		}
	}
	c.count(1, `SELECT count(*) FROM runs WHERE github->>'trigger'='push' AND actor='alice'`)
	c.count(5, `SELECT count(*) FROM jobs`)
	c.count(2, `SELECT count(*) FROM github_deliveries WHERE run_id IS NOT NULL`)
	c.count(1, `SELECT count(*) FROM publications WHERE check_id=123 AND sent IS NOT NULL`)
	if api.checks != 1 {
		t.Fatalf("expected one push marker, got %d", api.checks)
	}
}
