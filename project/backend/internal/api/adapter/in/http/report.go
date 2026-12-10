package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"time"

	models "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	apidomain "github.com/F1ameX/RepoPulse/project/backend/internal/api/domain"
	history "github.com/F1ameX/RepoPulse/project/backend/internal/report/domain"
)

type ReportService interface {
	GetReport(context.Context, models.VerifiedContext, string) (models.Report, error)
	ListReports(context.Context, models.VerifiedContext, *string) (history.HistoryPage, error)
}

func listReports(reports ReportService, resolver ContextResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		verified, err := resolveAnalysisContext(r, resolver)
		if errors.Is(err, models.ErrSessionRequired) || (err == nil && verified.UserID == nil) {
			writeError(w, 401, "LOGIN_REQUIRED", "Войдите, чтобы открыть историю отчётов")
			return
		}
		if err == nil {
			err = verified.Validate(time.Now())
		}
		if err != nil {
			writeAnalysisError(w, r, err)
			return
		}
		if reports == nil {
			notImplemented(w, r)
			return
		}
		var page history.HistoryPage
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		values := query["cursor"]
		if parseErr != nil || len(values) > 1 {
			err = history.ErrCursor
		} else {
			var cursor *string
			if len(values) == 1 {
				cursor = &values[0]
			}
			page, err = reports.ListReports(r.Context(), verified, cursor)
		}
		switch {
		case errors.Is(err, history.ErrCursor):
			writeJSON(w, 400, errorResponse{Error: apiError{Code: "VALIDATION_FAILED", Message: "Недействительный курсор истории", TraceID: w.Header().Get("X-Request-ID"), FieldErrors: []fieldError{{Field: "cursor", Code: "INVALID_FORMAT", Message: "Недействительный курсор истории"}}}})
		case errors.Is(err, apidomain.ErrReportUnavailable):
			writeError(w, 503, "INTERNAL_ERROR", "Не удалось загрузить историю")
		case err != nil:
			writeAnalysisError(w, r, err)
		default:
			for i := range page.Items {
				page.Items[i].OverallScore = publicScore(page.Items[i].OverallScore)
			}
			writeJSON(w, 200, page)
		}
	}
}

func getReport(reports ReportService, resolver ContextResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		verified, err := resolveAnalysisContext(r, resolver)
		if err == nil {
			err = verified.Validate(time.Now())
		}
		if err != nil {
			writeAnalysisError(w, r, err)
			return
		}
		if reports == nil {
			notImplemented(w, r)
			return
		}
		report, err := reports.GetReport(r.Context(), verified, r.PathValue("report_id"))
		if errors.Is(err, models.ErrNotFound) {
			writeError(w, 404, "REPORT_NOT_FOUND", "Отчёт недоступен")
			return
		}
		if errors.Is(err, apidomain.ErrReportUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "INTERNAL_ERROR", "Не удалось загрузить отчёт")
			return
		}
		if err != nil {
			writeAnalysisError(w, r, err)
			return
		}
		// Storage retains the unrounded values. Scores and coverage at the public JSON
		// boundary use the methodology's half-up rounding to one decimal place.
		report.OverallScore = publicScore(report.OverallScore)
		report.Coverage.Percentage = publicNumber(report.Coverage.Percentage)
		for i := range report.Categories {
			category := &report.Categories[i]
			category.Score = publicScore(category.Score)
			category.Coverage.Percentage = publicNumber(category.Coverage.Percentage)
			for j := range category.Metrics {
				metric := &category.Metrics[j]
				metric.NormalizedScore = publicScore(metric.NormalizedScore)
				metric.SampleScore = publicScore(metric.SampleScore)
			}
		}
		response := struct {
			models.Report
			AssessmentAt *time.Time     `json:"assessment_at"`
			CompletedAt  *time.Time     `json:"completed_at"`
			Window       *models.Window `json:"window"`
		}{Report: report}
		if !report.AssessmentAt.IsZero() {
			response.AssessmentAt = &report.AssessmentAt
		}
		if !report.CompletedAt.IsZero() {
			response.CompletedAt = &report.CompletedAt
		}
		if !report.Window.From.IsZero() && !report.Window.Until.IsZero() {
			response.Window = &report.Window
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func publicScore(value *float64) *float64 {
	if value == nil {
		return nil
	}
	rounded := publicNumber(*value)
	return &rounded
}

func publicNumber(value float64) float64 { return math.Round(value*10) / 10 }
