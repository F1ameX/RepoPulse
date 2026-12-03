package repository_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	analyzerapp "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/app"
)

func TestAnalyzerNormalStartupWithoutAIConfigurationStopsCleanly(t *testing.T) {
	pool := testDatabase(t)
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer provider.Close()
	t.Setenv("ANALYZER_DATABASE_URL", pool.Config().ConnConfig.ConnString())
	t.Setenv("ANALYZER_POLL_INTERVAL", "10ms")
	t.Setenv("GIGACHAT_CREDENTIALS", "")
	t.Setenv("GIGACHAT_ENDPOINT", provider.URL+"/generate")
	t.Setenv("GIGACHAT_OAUTH_ENDPOINT", provider.URL+"/oauth")
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if err := analyzerapp.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("normal fallback startup called an unconfigured provider")
	}
}
