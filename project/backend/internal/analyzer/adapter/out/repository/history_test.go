package repository_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/repository"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/storage"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	apidomain "github.com/F1ameX/RepoPulse/project/backend/internal/api/domain"
	history "github.com/F1ameX/RepoPulse/project/backend/internal/report/domain"
)

type historyResolver struct{ guest string }

func (r historyResolver) ResolveContext(_ context.Context, tokens apidomain.SessionTokens) (domain.VerifiedContext, error) {
	expires := time.Now().Add(time.Hour)
	v := domain.VerifiedContext{GuestSessionID: &r.guest, GuestExpiresAt: &expires}
	if tokens.AccountToken != nil {
		v.UserID = tokens.AccountToken
		v.AccountExpiresAt = &expires
	}
	return v, nil
}

func TestAccountHistoryFrozenAcrossPages(t *testing.T) {
	pool := testDatabase(t)
	ctx := t.Context()
	account, other, guest := domain.NewID(), domain.NewID(), domain.NewID()
	for id, kind := range map[string]string{account: "account", other: "account", guest: "guest"} {
		if _, err := pool.Exec(ctx, `INSERT INTO auth.principals(id,kind,created_at) VALUES($1,$2,now())`, id, kind); err != nil {
			t.Fatal(err)
		}
	}
	pg := repository.NewPostgres(pool)
	store := storage.NewService(pg)
	s, r := loadFixtures(t)
	tied := domain.UTC(time.Now().Add(time.Minute))
	publish := func(id, kind string, at time.Time, score *float64) string {
		t.Helper()
		a, err := store.CreateAccepted(ctx, identity(id, kind), domain.NewID(), s.Repository, s.Versions)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Start(ctx, a.ID, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		a, err = pg.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		r.OverallScore = score
		r.OverallReason = nil
		if score == nil {
			r.OverallReason = &domain.Reason{Code: "NO_DATA", Message: "Нет данных для общей оценки", CannotConclude: "Общий балл неизвестен"}
		}
		result, err := domain.NewResult(a, domain.NewID(), domain.NewID(), at, s.SnapshotData, r.ReportData)
		if err != nil {
			t.Fatal(err)
		}
		if err := pg.Complete(ctx, result); err != nil {
			t.Fatal(err)
		}
		return result.Report.ID
	}
	handler := reportHTTPHandler(t, pool, historyResolver{guest: guest})
	get := func(path, id string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/reports"+path, nil)
		req.AddCookie(&http.Cookie{Name: "repopulse_guest", Value: guest})
		if id != "" {
			req.AddCookie(&http.Cookie{Name: "repopulse_session", Value: id})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	page := func(path string, count int) history.HistoryPage {
		t.Helper()
		var p history.HistoryPage
		if err := json.Unmarshal(get(path, account, 200), &p); err != nil {
			t.Fatal(err)
		}
		if p.Items == nil || len(p.Items) != count {
			t.Fatalf("expected %d items: %+v", count, p)
		}
		return p
	}
	publish(guest, "guest", tied, nil)
	publish(other, "account", tied, nil)
	get("", "", 401)
	if p := page("?user_id="+guest, 0); p.NextCursor != nil {
		t.Fatal("empty page has cursor")
	}
	firstID := publish(account, "account", tied, nil)
	one := page("", 1)
	if one.NextCursor != nil || one.Items[0].ReportID != firstID || one.Items[0].OverallScore != nil || !one.Items[0].Partial {
		t.Fatal("incorrect single partial/null report")
	}
	original := string(get("/"+firstID, account, 200))
	get("/"+firstID, other, 404)
	ids := []string{firstID}
	zero := 0.0
	for len(ids) < 20 {
		ids = append(ids, publish(account, "account", tied, &zero))
	}
	if page("", 20).NextCursor != nil {
		t.Fatal("exactly twenty has another page")
	}
	ids = append(ids, publish(account, "account", tied, &zero))
	slices.Sort(ids)
	first := page("", 20)
	for i, item := range first.Items {
		if item.ReportID != ids[i] || !item.CompletedAt.Equal(tied) || (item.ReportID != firstID && (item.OverallScore == nil || *item.OverallScore != 0)) {
			t.Fatalf("incorrect item %d: %+v", i, item)
		}
	}
	if first.NextCursor == nil {
		t.Fatal("missing continuation")
	}
	next := "?cursor=" + *first.NextCursor
	newest := publish(account, "account", tied.Add(time.Second), &zero)
	for range 2 {
		last := page(next, 1)
		if last.NextCursor != nil || last.Items[0].ReportID != ids[20] {
			t.Fatal("continuation changed on retry")
		}
	}
	get(next, other, 400)
	get("?cursor=", account, 400)
	if page("", 20).Items[0].ReportID != newest || string(get("/"+firstID, account, 200)) != original {
		t.Fatal("refresh or immutable report mismatch")
	}
}
