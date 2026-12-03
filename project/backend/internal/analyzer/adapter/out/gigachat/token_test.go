package gigachat

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/explanation"
)

func TestOAuthFailureDoesNotExposeDetailsOrDiscardLiveToken(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unauthorized", 401, "private-key-and-token"},
		{"redirect", 302, ""},
		{"invalid JSON", 200, "private-key-and-token"},
		{"expired", 200, `{"access_token":"private-token","expires_at":1}`},
		{"trailing", 200, `{"access_token":"private-token","expires_at":9999999999999} {}`},
		{"oversized", 200, strings.Repeat("x", responseLimit+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "/redirect")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer s.Close()
			c, err := NewClient(Config{Credentials: "private-key", OAuthEndpoint: s.URL}, nil, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			c.token, c.expires = "previous-token", time.Now().Add(time.Hour)
			err = c.RefreshToken(t.Context())
			if err == nil || strings.Contains(err.Error(), "private") || calls.Load() != 1 || c.token != "previous-token" {
				t.Fatal("unsafe OAuth failure or retry")
			}
		})
	}
}

func TestOAuthLifecycleCancelsInflightRefresh(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-release }))
	defer s.Close()
	c, err := NewClient(Config{Credentials: "test-key", OAuthEndpoint: s.URL}, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.RunTokenRefresh(ctx) }()
	<-entered
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("OAuth did not stop with the app")
	}
}

func TestTLSVerificationIsMandatory(t *testing.T) {
	unsafe := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	if _, err := NewClient(Config{}, unsafe, nil, ""); err == nil {
		t.Fatal("TLS verification was disabled")
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"test","expires_at":9999999999999}`)
	}))
	defer s.Close()
	c, err := NewClient(Config{OAuthEndpoint: s.URL, Credentials: "key"}, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.RefreshToken(t.Context()); !errors.Is(err, explanation.ErrUnavailable) {
		t.Fatal("untrusted TLS certificate accepted")
	}
	trusted, err := NewClient(Config{OAuthEndpoint: s.URL, Credentials: "key"}, s.Client(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = trusted.RefreshToken(t.Context()); err != nil {
		t.Fatal("provided trusted roots were lost")
	}
}

func TestClonedALPNDoesNotNegotiateHTTP2(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 1 {
			t.Error("single-attempt transport negotiated HTTP/2")
		}
		_, _ = io.WriteString(w, `{"access_token":"test","expires_at":9999999999999}`)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	base := server.Client()
	base.Transport.(*http.Transport).TLSClientConfig.NextProtos = []string{"h2", "http/1.1"}
	client, err := NewClient(Config{OAuthEndpoint: server.URL, Credentials: "key"}, base, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = client.RefreshToken(t.Context()); err != nil {
		t.Fatal(err)
	}
}
