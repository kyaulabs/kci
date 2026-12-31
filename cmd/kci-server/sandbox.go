package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kyaulabs/kci/internal/controller"
)

type sandbox struct {
	appID, repository, publish int64
	path                       string
}

// Never interpret an operator's run or repository ID as octal or hex.
func (b *sandbox) flags(f *flag.FlagSet) {
	id := func(dst *int64) func(string) error {
		return func(raw string) error {
			n, err := strconv.ParseInt(raw, 10, 64)
			if *dst != 0 || err != nil || n <= 0 || strconv.FormatInt(n, 10) != raw {
				return errors.New("supply one positive decimal ID")
			}
			*dst = n
			return nil
		}
	}
	f.Func("sandbox-app-id", "outbound sandbox GitHub App `ID`", id(&b.appID))
	f.Func("sandbox-repository", "one enrolled outbound repository `ID`", id(&b.repository))
	f.Func("publish-simulation", "publish or reconcile a non-passing marker for one sandbox `runID`", id(&b.publish))
	f.Func("sandbox-jwt-file", "absolute `path` to an externally refreshed App JWT", func(path string) error {
		if b.path != "" || !filepath.IsAbs(path) {
			return errors.New("supply one absolute file path")
		}
		b.path = path
		return nil
	})
}

func (b sandbox) valid() bool {
	return b == (sandbox{}) || (b.appID > 0 && b.repository > 0 && b.path != "")
}

func (b sandbox) client() (*controller.GitHub, error) {
	if b.repository == 0 {
		return nil, nil
	}
	if _, err := b.jwt(); err != nil {
		return nil, err
	}
	// No environment proxy, custom API host, redirect handler or signing key.
	return &controller.GitHub{
		AppID: b.appID, SandboxRepository: b.repository, JWT: b.jwt,
		Transport: &http.Transport{
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  5 * time.Second,
			MaxResponseHeaderBytes: 32 << 10,
			IdleConnTimeout:        30 * time.Second,
		},
	}, nil
}

var compactJWT = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)

// The operator rotates a short-lived App JWT by atomic replacement. GitHub
// authenticates it; no claims from the local file are used for authorization.
func (b sandbox) jwt() (string, error) {
	invalid := errors.New("unavailable sandbox identity")
	f, err := os.OpenFile(b.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", invalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || (info.Mode() != 0400 && info.Mode() != 0600) {
		return "", invalid
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() {
		return "", invalid
	}
	const limit = 8192
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return "", invalid
	}
	value := strings.TrimSuffix(string(data), "\n")
	if !compactJWT.MatchString(value) {
		return "", invalid
	}
	return value, nil
}
