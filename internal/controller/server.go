package controller

import (
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"net/http"
	"time"
)

// Server authenticates every peer against this installation's client CA.
func Server(db *sql.DB, instance string, clients *x509.CertPool, app *GitHub) *http.Server {
	if clients == nil {
		clients = x509.NewCertPool()
	}
	return &http.Server{
		Handler:           service{db, instance, app}.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8192,
		TLSConfig: &tls.Config{
			MinVersion:             tls.VersionTLS13,
			ClientCAs:              clients,
			ClientAuth:             tls.RequireAndVerifyClientCert,
			SessionTicketsDisabled: true,
		},
	}
}
