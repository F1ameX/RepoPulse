package repository_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStoredReportReadWithUnavailableDatabase(t *testing.T) {
	// A closed pool exercises the actual repository error without a live database.
	pool, err := pgxpool.New(t.Context(), "postgres://localhost/postgres")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	handler := reportHTTPHandler(t, pool, historyResolver{guest: domain.NewID()})
	r := httptest.NewRequest(http.MethodGet, "/api/v1/reports/"+domain.NewID(), nil)
	r.AddCookie(&http.Cookie{Name: "repopulse_session", Value: domain.NewID()})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var body struct{ Error struct{ Code string } }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusServiceUnavailable || body.Error.Code != "INTERNAL_ERROR" {
		t.Fatalf("GET saved report: HTTP %d, code %s", w.Code, body.Error.Code)
	}
}
