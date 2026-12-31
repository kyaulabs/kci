package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxRotation(t *testing.T) {
	b := sandbox{appID: 9, repository: 42, path: filepath.Join(t.TempDir(), "fixture")}
	install := func(data string, mode os.FileMode) {
		t.Helper()
		next := b.path + ".new"
		if err := os.WriteFile(next, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(next, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, b.path); err != nil {
			t.Fatal(err)
		}
	}
	install("fixture.one.test\n", 0600)
	app, err := b.client()
	if err != nil {
		t.Fatal(err)
	}
	if app.SandboxRepository != 42 || app.AppID != 9 || len(app.WebhookSecret) != 0 {
		t.Fatal("sandbox configuration lost")
	}
	tr := app.Transport.(*http.Transport)
	if tr.Proxy != nil || tr.TLSClientConfig.InsecureSkipVerify || tr.ResponseHeaderTimeout <= 0 {
		t.Fatal("unexpected outbound transport")
	}
	install("fixture.two.test", 0400)
	if got, err := app.JWT(); err != nil || got != "fixture.two.test" {
		t.Fatal("replacement was not loaded")
	}
	for _, tc := range []struct {
		value string
		mode  os.FileMode
	}{
		{"fixture.invalid.test", 0640}, {"fixture.invalid.test", 0700}, {"fixture.invalid.test\nsecond", 0600}, {"invalid", 0600}, {strings.Repeat("x", 8192) + ".too.large", 0600},
	} {
		install(tc.value, tc.mode)
		if got, err := app.JWT(); err == nil || got != "" || strings.Contains(err.Error(), tc.value) {
			t.Fatalf("accepted or exposed invalid input (mode %o, size %d)", tc.mode, len(tc.value))
		}
	}
	install("fixture.link.test", 0600)
	if err := os.Rename(b.path, b.path+".target"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b.path+".target", b.path); err != nil {
		t.Fatal(err)
	}
	if _, err := app.JWT(); err == nil {
		t.Fatal("followed a symlink")
	}
}
