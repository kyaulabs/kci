package controller

import (
	"crypto/x509"
	"net/http/httptest"
	"testing"
)

func TestRequireClientCertificate(t *testing.T) {
	srv := Server(nil, "example.test", x509.NewCertPool(), nil)
	ts := httptest.NewUnstartedServer(srv.Handler)
	ts.TLS = srv.TLSConfig
	ts.StartTLS()
	defer ts.Close()
	resp, err := ts.Client().Get(ts.URL + "/")
	if err == nil {
		resp.Body.Close()
		t.Fatalf("unauthenticated TLS reached HTTP: %d", resp.StatusCode)
	}
}
