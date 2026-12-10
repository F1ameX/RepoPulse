package gigachat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/explanation"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/google/uuid"
)

type testSlot struct{ busy atomic.Bool }

func (s *testSlot) TryAcquireAI(ctx context.Context, _ string) (func(), bool) {
	if ctx.Err() != nil || !s.busy.CompareAndSwap(false, true) {
		return nil, false
	}
	return func() { s.busy.Store(false) }, true
}

func requestFixture() explanation.Request {
	return explanation.Request{CatalogVersion: "catalog", SchemaVersion: "schema", PromptVersion: "prompt", Pairs: []explanation.Pair{
		{FindingID: "f1", RecommendationID: "r1", Variants: []explanation.Variant{{ID: "short", Text: "Кратко 1"}, {ID: "expanded", Text: "Подробно 1"}}},
		{FindingID: "f2", RecommendationID: "r2", Variants: []explanation.Variant{{ID: "short", Text: "Кратко 2"}, {ID: "expanded", Text: "Подробно 2"}}},
	}}
}

const selections = `{"explanation_selections":[{"finding_id":"f1","recommendation_id":"r1","variant_id":"expanded"},{"finding_id":"f2","recommendation_id":"r2","variant_id":"short"}]}`

func envelope(content, finish, model string) string {
	b, _ := json.Marshal(map[string]any{"model": model, "choices": []any{map[string]any{
		"message": map[string]any{"role": "assistant", "content": content}, "finish_reason": finish}}})
	return string(b)
}

func authenticated(t *testing.T, handler http.HandlerFunc) (*Client, *atomic.Int32) {
	t.Helper()
	authCalls := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth" {
			authCalls.Add(1)
			id, err := uuid.Parse(r.Header.Get("RqUID"))
			if err != nil || id.Version() != 4 || r.Header.Get("Authorization") != "Basic test-key" {
				t.Error("invalid OAuth headers")
			}
			if err := r.ParseForm(); err != nil || r.Form.Get("scope") != DefaultScope {
				t.Error("invalid OAuth scope")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "private-access-token", "expires_at": time.Now().Add(time.Hour).UnixMilli()})
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	c, err := NewClient(Config{Endpoint: server.URL + "/generate", OAuthEndpoint: server.URL + "/oauth", Credentials: "test-key"}, nil, &testSlot{}, "account")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RefreshToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	return c, authCalls
}

func TestGenerationProjectionAndOneAttempt(t *testing.T) {
	var calls atomic.Int32
	c, auth := authenticated(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer private-access-token" {
			t.Error("invalid generation request")
		}
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model     string `json:"model"`
			Stream    bool   `json:"stream"`
			MaxTokens int    `json:"max_tokens"`
			Messages  []struct {
				Content string `json:"content"`
			} `json:"messages"`
			ResponseFormat struct {
				Type   string         `json:"type"`
				Strict bool           `json:"strict"`
				Schema map[string]any `json:"schema"`
			} `json:"response_format"`
		}
		if json.Unmarshal(body, &payload) != nil || payload.Model != DefaultModel || payload.Stream || payload.MaxTokens != 2048 ||
			payload.ResponseFormat.Type != "json_schema" || !payload.ResponseFormat.Strict || payload.ResponseFormat.Schema["additionalProperties"] != false || len(payload.Messages) != 2 {
			t.Error("generation configuration does not match FR-29")
		}
		var projected explanation.Request
		if json.Unmarshal([]byte(payload.Messages[1].Content), &projected) != nil || len(projected.Pairs) != 2 {
			t.Error("missing explicit catalogue projection")
		}
		for _, forbidden := range []string{"private-access-token", "test-key", "raw_value", "evidence", "repository", "overall_score"} {
			if strings.Contains(string(body), forbidden) {
				t.Errorf("unexpected outbound field: %s", forbidden)
			}
		}
		_, _ = io.WriteString(w, envelope(selections, "stop", DefaultModel+":1.0"))
	})
	ctx := domain.WithHTTPInputBudget(t.Context())
	if domain.HTTPAttemptsRemaining(ctx, domain.HTTPLLM) != 1 {
		t.Fatal("OAuth consumed the analysis budget")
	}
	result, err := c.Select(ctx, requestFixture())
	if err != nil || result.Model == nil || *result.Model != DefaultModel+":1.0" || string(result.Payload) != selections {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if _, err := c.Select(ctx, requestFixture()); !errors.Is(err, explanation.ErrBudget) {
		t.Fatal("second HTTP attempt was admitted")
	}
	if calls.Load() != 1 || auth.Load() != 1 {
		t.Fatal("generation retried or refreshed authentication inside a job")
	}
}

func TestProviderFailuresAreSafeAndNeverRetry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unauthorized", 401, "private-provider-token", explanation.ErrUnavailable},
		{"forbidden", 403, "private-provider-token", explanation.ErrUnavailable},
		{"quota", 429, "private-provider-token", explanation.ErrUnavailable},
		{"server", 503, "private-provider-token", explanation.ErrUnavailable},
		{"redirect", 302, "", explanation.ErrUnavailable},
		{"broken envelope", 200, "private-provider-token", explanation.ErrInvalidResponse},
		{"trailing JSON", 200, envelope(selections, "stop", DefaultModel) + " {}", explanation.ErrInvalidResponse},
		{"unfinished", 200, envelope(selections, "length", DefaultModel), explanation.ErrInvalidResponse},
		{"refusal", 200, envelope("Отказ", "blacklist", DefaultModel), explanation.ErrInvalidResponse},
		{"unknown model", 200, envelope(selections, "stop", "private-provider-token"), explanation.ErrInvalidResponse},
		{"empty choices", 200, `{"model":"GigaChat-2","choices":[]}`, explanation.ErrInvalidResponse},
		{"oversized", 200, strings.Repeat("x", responseLimit+1), explanation.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c, auth := authenticated(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "/must-not-follow")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			ctx := domain.WithHTTPInputBudget(t.Context())
			result, err := c.Select(ctx, requestFixture())
			if !errors.Is(err, tc.want) || strings.Contains(fmt.Sprint(err), "private") || len(result.Payload) != 0 {
				t.Fatalf("unsafe failure: %v", err)
			}
			if tc.status != http.StatusOK {
				var status *HTTPError
				if !errors.As(err, &status) || status.StatusCode != tc.status {
					t.Fatal("safe provider status was lost")
				}
			}
			if calls.Load() != 1 || auth.Load() != 1 || domain.HTTPAttemptsRemaining(ctx, domain.HTTPLLM) != 0 {
				t.Fatal("failure did not consume exactly one generation attempt")
			}
		})
	}
}

func TestAdmissionSkipsDoNotSpendAttempts(t *testing.T) {
	var calls atomic.Int32
	c, _ := authenticated(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	for _, name := range []string{"no configuration", "no token", "expired token", "no pairs", "busy slot", "deadline", "budget"} {
		t.Run(name, func(t *testing.T) {
			client := &Client{config: c.config, http: c.http, slot: c.slot, account: c.account, token: c.token, expires: c.expires}
			input := requestFixture()
			ctx := domain.WithHTTPInputBudget(t.Context())
			wantRemaining := 1
			switch name {
			case "no configuration":
				client.config.Credentials = ""
			case "no token":
				client.token = ""
			case "expired token":
				client.expires = time.Now().Add(-time.Second)
			case "no pairs":
				input.Pairs = nil
			case "busy slot":
				slot := &testSlot{}
				slot.busy.Store(true)
				client.slot = slot
			case "deadline":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "budget":
				_ = domain.TakeHTTPAttempt(ctx, domain.HTTPLLM)
				wantRemaining = 0
			}
			result, err := client.Select(ctx, input)
			if err == nil || result.Model != nil || calls.Load() != 0 || domain.HTTPAttemptsRemaining(ctx, domain.HTTPLLM) != wantRemaining {
				t.Fatal("skipped call spent budget or invented model metadata")
			}
		})
	}
}

func TestTimeoutAndNetworkFailure(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprint(timeout), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			c, auth := authenticated(t, func(w http.ResponseWriter, r *http.Request) { close(entered); <-release })
			if !timeout {
				c.config.Endpoint = "http://127.0.0.1:1/generate"
			}
			ctx, cancel := context.WithTimeout(domain.WithHTTPInputBudget(t.Context()), 100*time.Millisecond)
			defer cancel()
			result, err := c.Select(ctx, requestFixture())
			close(release)
			want := explanation.ErrUnavailable
			if timeout {
				want = explanation.ErrTimeout
				<-entered
			}
			if !errors.Is(err, want) || result.Model == nil || *result.Model != DefaultModel || auth.Load() != 1 || domain.HTTPAttemptsRemaining(ctx, domain.HTTPLLM) != 0 {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestNoOAuthOnGenerationAndSharedSlot(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	c, auth := authenticated(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(entered)
		<-release
		_, _ = io.WriteString(w, envelope(selections, "stop", DefaultModel))
	})
	done := make(chan error, 1)
	go func() { _, err := c.Select(domain.WithHTTPInputBudget(t.Context()), requestFixture()); done <- err }()
	<-entered
	ctx := domain.WithHTTPInputBudget(t.Context())
	result, err := c.Select(ctx, requestFixture())
	close(release)
	if firstErr := <-done; firstErr != nil {
		t.Fatal(firstErr)
	}
	if !errors.Is(err, explanation.ErrUnavailable) || result.Model != nil || calls.Load() != 1 || auth.Load() != 1 || domain.HTTPAttemptsRemaining(ctx, domain.HTTPLLM) != 1 {
		t.Fatal("busy account waited or consumed an attempt")
	}
}

func TestConfigurationRejectsUnsafeEndpoints(t *testing.T) {
	c, err := NewClient(Config{}, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	transport := c.http.Transport.(*http.Transport)
	if !transport.DisableKeepAlives || transport.ForceAttemptHTTP2 || transport.Protocols == nil || transport.Protocols.HTTP2() {
		t.Fatal("transport can silently replay a generation request")
	}
	for _, endpoint := range []string{"http://example.com/generate", "https://user:secret@example.com/generate", "https://example.com/?token=secret", "file:///tmp/provider"} {
		_, err := NewClient(Config{Endpoint: endpoint}, nil, nil, "")
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe endpoint configuration")
		}
	}
}
