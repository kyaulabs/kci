// Command kci-server serves or advances simulations. GitHub is opt-in.
package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"time"

	"github.com/kyaulabs/kci/internal/controller"
	"github.com/lib/pq"
)

func main() {
	instance := flag.String("instance", "", "installation identity")
	socket := flag.String("socket", "/run/postgresql", "PostgreSQL Unix socket directory")
	database := flag.String("database", "kci", "PostgreSQL database")
	simulate := flag.Bool("simulate-once", false, "advance one simulated job; sandbox ticks never publish")
	var box sandbox
	box.flags(flag.CommandLine)
	ca := flag.String("client-ca", "", "installation client CA bundle")
	cert := flag.String("cert", "", "server certificate chain")
	key := flag.String("key", "", "server key file")
	flag.Parse()
	once := *simulate || box.publish > 0
	if !box.valid() || (*simulate && box.publish > 0) || flag.NArg() != 0 ||
		!regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,127}$`).MatchString(*instance) ||
		!filepath.IsAbs(*socket) || *database == "" || (!once && (*ca == "" || *cert == "" || *key == "")) ||
		(once && (*ca != "" || *cert != "" || *key != "")) {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*instance, *socket, *database, *ca, *cert, *key, box); err != nil {
		// Database and TLS errors can contain operator-controlled details.
		fmt.Fprintln(os.Stderr, "controller unavailable: check installation, migrations, socket, grants, TLS and sandbox configuration")
		os.Exit(1)
	}
}

func run(instance, socket, database, ca, cert, key string, box sandbox) error {
	// Use only the local service account and peer authentication, not a DSN
	// or the invoking shell's PostgreSQL connection settings.
	account, err := user.Current()
	if err != nil {
		return err
	}
	conn, err := pq.NewConnectorConfig(pq.Config{
		Host: socket, Port: 5432, User: account.Username, Database: database,
		SSLMode: pq.SSLModeDisable, ConnectTimeout: 5 * time.Second,
		Runtime: map[string]string{"search_path": "kci", "role": "kci_controller", "client_encoding": "UTF8"},
	})
	if err != nil {
		return err
	}
	db := sql.OpenDB(conn)
	defer db.Close()
	db.SetMaxOpenConns(16)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var name string
	err = db.QueryRowContext(ctx, `SELECT name FROM installation WHERE name=$1
		AND to_regclass('kci.publications') IS NOT NULL AND to_regclass('kci.github_deliveries') IS NOT NULL
		AND ($2::bigint=0 OR EXISTS(SELECT 1 FROM repositories WHERE instance=$1 AND id=$2 AND github_mode='outbound'))`, instance, box.repository).Scan(&name)
	if err != nil {
		return err
	}
	app, err := box.client()
	if err != nil {
		return err
	}
	if box.publish > 0 {
		return controller.PublishSimulation(ctx, db, instance, app, box.publish)
	}
	if ca == "" {
		return controller.Simulate(ctx, db, instance, app)
	}
	bundle, err := os.ReadFile(ca)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(bundle) {
		return errors.New("invalid client CA")
	}
	srv := controller.Server(db, instance, roots, app)
	srv.Addr = "127.0.0.1:8443"
	return srv.ListenAndServeTLS(cert, key)
}
