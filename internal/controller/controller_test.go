//go:build integration

package controller

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
)

const (
	revision = "1234567890123456789012345678901234567890"
	runs     = "/v1/repositories/42/runs"
)

// Never connect to a developer's existing database. Use peer authentication
// on a private socket and give only the test administrator schema ownership.
type cluster struct {
	t      *testing.T
	socket string
	admin  *sql.DB
}

func (c cluster) tool(name string, args ...string) {
	c.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "PGHOST=" + c.socket, "PGDATABASE=postgres", "PGPASSFILE=" + os.DevNull}
	if out, err := cmd.CombinedOutput(); err != nil {
		c.t.Fatalf("%s: %v: %s", name, err, out)
	}
}

func (c cluster) connect(runtime bool) *sql.DB {
	c.t.Helper()
	account, err := user.Current()
	if err != nil {
		c.t.Fatal(err)
	}
	settings := map[string]string{"search_path": "kci", "client_encoding": "UTF8"}
	if runtime {
		settings["role"] = "kci_controller"
	}
	conn, err := pq.NewConnectorConfig(pq.Config{Host: c.socket, Port: 5432, Database: "postgres", User: account.Username,
		SSLMode: pq.SSLModeDisable, Runtime: settings, ConnectTimeout: 5 * time.Second})
	if err != nil {
		c.t.Fatal(err)
	}
	db := sql.OpenDB(conn)
	c.t.Cleanup(func() { db.Close() })
	if err := db.Ping(); err != nil {
		c.t.Fatal(err)
	}
	return db
}

func database(t *testing.T) cluster {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kci-pg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := cluster{t: t, socket: dir}
	data := filepath.Join(dir, "db")
	c.tool("initdb", "-D", data, "--locale=C", "-E", "UTF8", "--auth-local=peer", "--auth-host=reject")
	c.tool("pg_ctl", "-D", data, "-o", "-c listen_addresses='' -k "+dir+" -c unix_socket_permissions=0700 -c jit=off", "-l", dir+"/server.log", "-w", "start")
	t.Cleanup(func() { c.tool("pg_ctl", "-D", data, "-m", "fast", "-w", "stop") })
	c.admin = c.connect(false)
	c.exec("CREATE ROLE kci_controller NOLOGIN")
	return c
}

func (c cluster) exec(query string, args ...any) {
	c.t.Helper()
	if _, err := c.admin.Exec(query, args...); err != nil {
		c.t.Fatal(err)
	}
}

func (c cluster) count(want int, query string) {
	c.t.Helper()
	var got int
	if err := c.admin.QueryRow(query).Scan(&got); err != nil || got != want {
		c.t.Fatalf("%s = %d, want %d: %v", query, got, want, err)
	}
}

func (c cluster) install() {
	paths, err := filepath.Glob("migrations/*.sql")
	if err != nil {
		c.t.Fatal(err)
	}
	for _, path := range paths {
		c.tool("psql", "-X", "-v", "ON_ERROR_STOP=1", "-f", path)
	}
}

func (c cluster) enroll() {
	c.exec(`INSERT INTO installation(name,paused) VALUES ('example.test',false)`)
	c.exec(`INSERT INTO repositories VALUES (42,'example.test','refs/heads/main',$1,1,$2)`, revision, "schema=1\nprofiles=['go@1']\nproject.name='clockwork'")
	c.exec(`INSERT INTO grants VALUES (42,'alice',now()+interval '1 hour')`)
}

func request(method, path, actor string) *http.Request {
	r := httptest.NewRequest(method, "https://example.test"+path, nil)
	uri, _ := url.Parse("spiffe://example.test/actor/" + actor)
	cert := &x509.Certificate{URIs: []*url.URL{uri}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}}
	r.Header.Set("Idempotency-Key", "delivery-1")
	r.Header.Set("Kci-Revision", revision)
	return r
}

func call(t *testing.T, h http.Handler, r *http.Request, status int) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %s", r.Method, r.URL.Path, w.Code, status, w.Body.String())
	}
	return w.Body.Bytes()
}

func fixture(t *testing.T) (cluster, *sql.DB, http.Handler) {
	c := database(t)
	c.install()
	c.enroll()
	db := c.connect(true)
	h := service{db, "example.test", nil}.handler()
	call(t, h, request("POST", runs, "alice"), 202)
	return c, db, h
}

func claim(t *testing.T, s service, worker string) lease {
	t.Helper()
	l, err := s.claim(t.Context(), worker)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func complete(t *testing.T, s service, outcome string) lease {
	t.Helper()
	l := claim(t, s, "sim")
	for _, state := range []string{"running", outcome} {
		if err := s.advance(t.Context(), l, state); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestPausedRestore(t *testing.T) {
	c, db, h := fixture(t)
	call(t, h, request("POST", runs+"/1/cancel", "alice"), 200)
	if err := Simulate(t.Context(), db, "example.test", nil); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pending", "active"} {
		r := request("POST", runs, "alice")
		r.Header.Set("Idempotency-Key", key)
		call(t, h, r, 202)
	}
	call(t, h, request("POST", runs+"/2/cancel", "alice"), 200)
	old := claim(t, service{db, "example.test", nil}, "lost")
	c.exec(`UPDATE installation SET paused=true`)
	backup := filepath.Join(c.socket, "backup.dump")
	c.tool("pg_dump", "-Fc", "-f", backup)
	start := time.Now()
	restored := database(t)
	restored.tool("pg_restore", "--exit-on-error", "-d", "postgres", backup)
	runtimeDB := restored.connect(true)
	if err := Simulate(t.Context(), runtimeDB, "example.test", nil); err != nil {
		t.Fatal(err)
	}
	restored.count(3, `SELECT count(*) FROM runs`)
	restored.count(1, `SELECT count(*) FROM audit WHERE event='leased'`)
	restored.count(1, `SELECT count(*) FROM publications WHERE sent IS NOT NULL`)
	t.Logf("paused restore: %s, all three snapshot runs present", time.Since(start))
	restored.exec(`UPDATE installation SET paused=false`)
	s := service{runtimeDB, "example.test", nil}
	if err := s.advance(t.Context(), old, "running"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("pre-restore lease accepted: %v", err)
	}
	if err := Simulate(t.Context(), runtimeDB, s.instance, nil); err != nil {
		t.Fatal(err)
	}
	restored.count(2, `SELECT count(*) FROM audit WHERE event='published:simulated'`)
	restored.count(1, `SELECT count(*) FROM jobs WHERE attempt=2 AND status='passed'`)
}

func TestRedeliveryWithoutRebuild(t *testing.T) {
	c, db, _ := fixture(t)
	s := service{db, "example.test", nil}
	for range 4 {
		complete(t, s, "passed")
	}
	c.exec(`REVOKE UPDATE(sent) ON publications FROM kci_controller`)
	if err := Simulate(t.Context(), db, s.instance, nil); err == nil {
		t.Fatal("reporting outage not detected")
	}
	c.count(1, `SELECT count(*) FROM runs WHERE status='passed'`)
	c.count(1, `SELECT count(*) FROM publications WHERE sent IS NULL`)
	c.exec(`GRANT UPDATE(sent) ON publications TO kci_controller`)
	for range 2 {
		if err := Simulate(t.Context(), c.connect(true), s.instance, nil); err != nil {
			t.Fatal(err)
		}
	}
	c.count(1, `SELECT count(*) FROM publications WHERE sent IS NOT NULL`)
	c.count(1, `SELECT count(*) FROM audit WHERE event='published:simulated'`)
	c.count(5, `SELECT count(*) FROM audit WHERE event='leased'`)
}

func TestFailedCheckBlocksRemainingWork(t *testing.T) {
	c, db, _ := fixture(t)
	complete(t, service{db, "example.test", nil}, "failed")
	c.count(1, `SELECT count(*) FROM runs WHERE status='failed'`)
	c.count(4, `SELECT count(*) FROM jobs WHERE status='blocked'`)
	c.count(1, `SELECT count(*) FROM audit WHERE event='verdict:failed'`)
}

func TestTerminalVerdict(t *testing.T) {
	c, db, _ := fixture(t)
	s := service{db, "example.test", nil}
	for range 4 {
		complete(t, s, "passed")
	}
	c.count(0, `SELECT count(*) FROM runs WHERE status='passed'`)
	last := complete(t, s, "passed")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s.db = c.connect(true)
	if err := s.advance(t.Context(), last, "failed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("replaced a verdict: %v", err)
	}
	h := s.handler()
	for _, r := range []*http.Request{request("GET", runs+"/1", "alice"), request("POST", runs+"/1/cancel", "alice")} {
		var result run
		if err := json.Unmarshal(call(t, h, r, 200), &result); err != nil || result.Status != "passed" {
			t.Fatalf("terminal status: %+v, %v", result, err)
		}
	}
	c.count(1, `SELECT count(*) FROM audit WHERE event='verdict:passed'`)
}

func TestCancelFencesLease(t *testing.T) {
	c, db, h := fixture(t)
	s := service{db, "example.test", nil}
	claim(t, s, "sim")
	for range 2 {
		call(t, h, request("POST", runs+"/1/cancel", "alice"), 200)
	}
	c.count(1, `SELECT count(*) FROM runs WHERE status='cancelled'`)
	c.count(5, `SELECT count(*) FROM jobs WHERE status='cancelled' AND expires IS NULL`)
	c.count(1, `SELECT count(*) FROM audit WHERE actor='alice' AND event='cancelled'`)
	if _, err := s.claim(t.Context(), "later"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("reclaimed cancellation: %v", err)
	}
}

func TestReassignment(t *testing.T) {
	c, db, _ := fixture(t)
	s := service{db, "example.test", nil}
	first := claim(t, s, "lost")
	if err := s.advance(t.Context(), first, "running"); err != nil {
		t.Fatal(err)
	}
	c.exec(`UPDATE jobs SET expires=clock_timestamp()-interval '1 second' WHERE expires IS NOT NULL`)
	second := claim(t, service{c.connect(true), s.instance, nil}, "replacement")
	if first.Job != second.Job || first.Run != second.Run || second.Attempt != 2 {
		t.Fatalf("reassigned wrong job: %+v -> %+v", first, second)
	}
	c.count(1, `SELECT count(*) FROM audit WHERE event='expired' AND attempt=1`)
	if err := s.advance(t.Context(), second, "running"); err != nil {
		t.Fatal(err)
	}
	if err := s.advance(t.Context(), first, "passed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale lease completion: %v", err)
	}
	c.count(1, `SELECT count(*) FROM jobs WHERE status='running' AND worker='replacement' AND attempt=2`)
	c.count(0, `SELECT count(*) FROM audit WHERE event='passed'`)
}

func TestConcurrentClaim(t *testing.T) {
	c, db, _ := fixture(t)
	s := service{db, "example.test", nil}
	start := make(chan struct{})
	var wg sync.WaitGroup
	claimed := make(chan lease, 8)
	for i := range 8 {
		wg.Go(func() {
			<-start
			l, err := s.claim(t.Context(), fmt.Sprintf("sim-%d", i))
			if err == nil {
				claimed <- l
			} else if !errors.Is(err, sql.ErrNoRows) {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	close(claimed)
	if len(claimed) != 1 {
		t.Fatalf("claimed %d times, want one ready job", len(claimed))
	}
	if l := <-claimed; l.Job != "go.mod" || l.Attempt != 1 {
		t.Fatalf("unexpected lease: %+v", l)
	}
	c.count(1, `SELECT count(*) FROM audit WHERE event='leased' AND actor LIKE 'worker:sim-%'`)
}

func TestUpgradePublicationQueue(t *testing.T) {
	c := database(t)
	c.tool("psql", "-X", "-v", "ON_ERROR_STOP=1", "-f", "migrations/001_runs.sql")
	c.enroll()
	// Seed a pre-upgrade row without running a newer controller on schema 001.
	c.exec(`INSERT INTO runs(repository,actor,request_key,ref,revision,policy,plan)
		SELECT id,'alice','delivery-1',ref,revision,policy,'{}' FROM repositories`)
	c.tool("psql", "-X", "-v", "ON_ERROR_STOP=1", "-f", "migrations/002_publications.sql")
	c.tool("psql", "-X", "-v", "ON_ERROR_STOP=1", "-f", "migrations/003_github.sql")
	h := service{c.connect(true), "example.test", nil}.handler()
	r := request("POST", runs, "alice")
	r.Header.Set("Idempotency-Key", "delivery-2")
	call(t, h, r, 202)
	c.count(2, `SELECT count(*) FROM publications p JOIN runs r ON r.id=p.run_id WHERE p.sent IS NULL AND r.status='queued'`)
}

func TestPlanPreviewMatchesSimulation(t *testing.T) {
	_, _, h := fixture(t)
	var preview struct {
		Plan struct {
			Digest string
			Checks []struct{ ID string }
		}
		Revision string
		Ref      string
	}
	if err := json.Unmarshal(call(t, h, request("GET", "/v1/repositories/42/plan", "alice"), 200), &preview); err != nil {
		t.Fatal(err)
	}
	var status struct {
		Digest    string `json:"plan_digest"`
		Simulated bool
		Version   int `json:"schema_version"`
	}
	if err := json.Unmarshal(call(t, h, request("GET", runs+"/1", "alice"), 200), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Simulated || status.Version != 1 || preview.Plan.Digest == "" || status.Digest != preview.Plan.Digest || preview.Ref != "refs/heads/main" || preview.Revision != revision || len(preview.Plan.Checks) != 5 {
		t.Fatalf("preview: %+v; status: %+v", preview, status)
	}
}

func TestServerCommand(t *testing.T) {
	c, _, _ := fixture(t)
	bin := filepath.Join(t.TempDir(), "kci-server")
	build := exec.Command("go", "build", "-mod=readonly", "-o", bin, "../../cmd/kci-server")
	t.Setenv("CGO_ENABLED", "0")
	t.Setenv("GOFLAGS", "")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s: %v", out, err)
	}
	run := func(instance string) error {
		cmd := exec.Command(bin, "-database", "postgres", "-socket", c.socket, "-instance", instance, "-simulate-once")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		return cmd.Run()
	}
	if err := run("unrelated.test"); err == nil {
		t.Fatal("accepted wrong installation")
	}
	if err := run("example.test"); err != nil {
		t.Fatalf("simulator: %v", err)
	}
	c.count(1, `SELECT count(*) FROM jobs WHERE status='passed' AND name='go.mod'`)

	// A paused disposable installation exercises real argument parsing and
	// database binding without allowing any requests to GitHub.
	c.exec(`UPDATE installation SET paused=true,github_installation=12,github_org=71`)
	c.exec(`UPDATE repositories SET github_installation=12,github_org=71,github_name='example/clockwork',github_mode='outbound'`)
	path := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(path, []byte("synthetic.app.fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sandbox := func(want int, options ...string) {
		t.Helper()
		args := []string{"-database", "postgres", "-socket", c.socket, "-instance", "example.test"}
		cmd := exec.Command(bin, append(args, options...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || bytes.Contains(out, []byte("synthetic.app.fixture")) {
			t.Fatalf("sandbox command: %v, want exit %d and no disclosure", err, want)
		}
	}
	flags := []string{"-sandbox-app-id", "9", "-sandbox-jwt-file", path, "-sandbox-repository", "42"}
	sandbox(0, append(flags, "-simulate-once")...)
	sandbox(2, "-simulate-once", "-sandbox-repository", "42")
	sandbox(2, "-publish-simulation", "1")
	sandbox(2, append(flags, "-simulate-once", "-publish-simulation", "1")...)
	sandbox(2, append(flags, "-publish-simulation", "01")...)
	sandbox(2, append(flags, "-publish-simulation", "1", "-publish-simulation", "2")...)
	sandbox(2, append(flags, "-sandbox-repository", "42", "-simulate-once")...)
	sandbox(1, append(flags, "-publish-simulation", "1")...)
	flags[5] = "99"
	sandbox(1, append(flags, "-simulate-once")...)
}

func TestMutualTLS(t *testing.T) {
	_, db, _ := fixture(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := url.Parse("spiffe://example.test/actor/alice")
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), URIs: []*url.URL{identity}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	srv := Server(db, "example.test", roots, nil)
	ts := httptest.NewUnstartedServer(srv.Handler)
	ts.TLS = srv.TLSConfig
	ts.StartTLS()
	defer ts.Close()
	client := ts.Client()
	client.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}}
	resp, err := client.Get(ts.URL + runs + "/1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Request-ID") == "" {
		t.Fatalf("authenticated lookup: %d", resp.StatusCode)
	}
}

func TestInvalidSubmission(t *testing.T) {
	c, db, h := fixture(t)
	r := request("POST", runs, "alice")
	r.Header.Add("Idempotency-Key", "second")
	call(t, h, r, 400)
	r = request("POST", runs, "alice")
	r.Header.Set("Kci-Revision", "abc")
	call(t, h, r, 409)
	r = request("POST", runs, "alice")
	r.ContentLength = 1
	call(t, h, r, 400)
	c.exec(`UPDATE repositories SET policy=2`)
	call(t, h, request("POST", runs, "alice"), 409)
	if _, err := db.Exec(`UPDATE repositories SET policy=1`); err == nil {
		t.Fatal("controller could rewrite operator policy")
	}
	c.count(1, `SELECT count(*) FROM runs`)
}

func TestRevokedLease(t *testing.T) {
	c, db, h := fixture(t)
	s := service{db, "example.test", nil}
	l := claim(t, s, "sim")
	c.exec(`DELETE FROM grants`)
	call(t, h, request("GET", runs+"/1", "alice"), 403)
	c.exec(`INSERT INTO grants VALUES(42,'alice',now()+interval '1 hour')`)
	if err := s.advance(t.Context(), l, "running"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old grant revived a lease: %v", err)
	}
	c.count(1, `SELECT count(*) FROM runs WHERE status='cancelled'`)
}

func TestInstallationBinding(t *testing.T) {
	c, _, _ := fixture(t)
	if _, err := c.admin.Exec(`UPDATE installation SET name='elsewhere.test'`); err == nil {
		t.Fatal("changing the instance would transfer the previous installation's grants and history")
	}
}

func TestScopedStatus(t *testing.T) {
	c, _, h := fixture(t)
	path := runs + "/1"
	var result run
	if err := json.Unmarshal(call(t, h, request("GET", path, "alice"), 200), &result); err != nil || result.Revision != revision || result.Status != "queued" || result.Digest == "" {
		t.Fatalf("status: %+v, %v", result, err)
	}
	c.exec(`INSERT INTO grants VALUES (42,'bob',now()+interval '1 hour')`)
	wrong := request("GET", path, "alice")
	wrong.TLS.VerifiedChains[0][0].URIs[0].Host = "elsewhere.test"
	for _, r := range []*http.Request{wrong, request("GET", path, "bob"), request("GET", "/v1/repositories/9/runs/1", "alice"), request("GET", path+"/logs", "bob"), request("GET", path+"/artifacts", "bob"), request("POST", runs, "mallory")} {
		if got := string(call(t, h, r, 403)); got != "Forbidden\n" {
			t.Fatalf("disclosure: %q", got)
		}
	}
	c.count(6, "SELECT count(*) FROM audit WHERE event='denied'")
	c.count(1, "SELECT count(*) FROM runs")
}

func TestSubmitSurvivesRestart(t *testing.T) {
	c := database(t)
	c.install()
	c.enroll()
	db := c.connect(true)
	h := service{db, "example.test", nil}.handler()
	responses := make([]*httptest.ResponseRecorder, 8)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range responses {
		wg.Go(func() {
			w := httptest.NewRecorder()
			<-start
			h.ServeHTTP(w, request("POST", runs, "alice"))
			responses[i] = w
		})
	}
	close(start)
	wg.Wait()
	for _, w := range responses {
		if w.Code != http.StatusAccepted || w.Body.String() != responses[0].Body.String() {
			t.Fatalf("inconsistent submission: %d %s", w.Code, w.Body.String())
		}
	}
	first := responses[0].Body.Bytes()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	again := call(t, service{c.connect(true), "example.test", nil}.handler(), request("POST", runs, "alice"), http.StatusAccepted)
	var a, b struct {
		ID     int64  `json:"run_id"`
		Status string `json:"status"`
	}
	if json.Unmarshal(first, &a) != nil || json.Unmarshal(again, &b) != nil || a.ID <= 0 || a != b || a.Status != "queued" {
		t.Fatalf("different runs: %s %s", first, again)
	}
	c.count(1, "SELECT count(*) FROM runs")
	c.count(5, "SELECT count(*) FROM jobs")
	c.count(1, "SELECT count(*) FROM audit WHERE event='submitted' AND actor='alice'")
}
