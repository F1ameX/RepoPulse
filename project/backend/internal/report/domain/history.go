package domain

import (
	"errors"
	"time"

	analyzer "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

const PageSize = 20

var (
	ErrCursor        = errors.New("invalid history cursor")
	ErrLoginRequired = errors.New("account required for history")
)

type Summary struct {
	ReportID     string                      `json:"report_id"`
	Repository   analyzer.RepositoryMetadata `json:"repository"`
	CompletedAt  time.Time                   `json:"completed_at"`
	OverallScore *float64                    `json:"overall_score"`
	Partial      bool                        `json:"partial"`
}

type HistoryPage struct {
	Items      []Summary `json:"items"`
	NextCursor *string   `json:"next_cursor"`
}
