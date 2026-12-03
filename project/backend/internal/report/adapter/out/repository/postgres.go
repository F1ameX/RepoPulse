package repository

import (
	"context"
	"encoding/json"
	"errors"

	analyzer "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/F1ameX/RepoPulse/project/backend/internal/report/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

func (p *Postgres) FindReusable(ctx context.Context, owner analyzer.Owner, key []byte, hash string) (domain.Report, error) {
	var body []byte
	var reportID, analysisID string
	err := p.pool.QueryRow(ctx, `SELECT r.payload,r.id::text,a.id::text FROM report.reports r
		JOIN auth.principals p ON p.id=r.owner_id
		JOIN analyzer.analyses a ON a.id=r.analysis_id AND a.owner_id=r.owner_id AND a.report_id=r.id
		WHERE r.owner_id=$1 AND p.kind=$2 AND a.status='completed'
			AND r.freshness_confirmed AND r.freshness_hash=$3 AND r.freshness_key=$4::jsonb
		ORDER BY r.completed_at DESC,r.id ASC LIMIT 1`, owner.ID, owner.Kind, hash, key).Scan(&body, &reportID, &analysisID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Report{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Report{}, errors.New("report storage unavailable")
	}
	var report domain.Report
	if json.Unmarshal(body, &report) != nil || report.ID != reportID || report.AnalysisID != analysisID {
		return domain.Report{}, errors.New("invalid stored report")
	}
	return report, nil
}

func (p *Postgres) Get(ctx context.Context, id string) (domain.Report, string, error) {
	var body []byte
	var ownerID string
	// A principal ID has one kind in Auth. Matching either live verified context
	// retains the original guest's access after login without transferring ownership.
	err := p.pool.QueryRow(ctx, `SELECT payload,owner_id::text FROM report.reports WHERE id=$1`, id).Scan(&body, &ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Report{}, ownerID, domain.ErrNotFound
	}
	if err != nil {
		return domain.Report{}, ownerID, errors.New("report storage unavailable")
	}
	var report domain.Report
	if json.Unmarshal(body, &report) != nil || report.ID != id {
		return domain.Report{}, ownerID, errors.New("invalid stored report")
	}
	return report, ownerID, nil
}
