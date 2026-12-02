package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	analyzer "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/F1ameX/RepoPulse/project/backend/internal/report/domain"
	"github.com/jackc/pgx/v5"
)

func (p *Postgres) List(ctx context.Context, owner string, cursor *string) (domain.HistoryPage, error) {
	var view, anchor string
	if cursor != nil {
		var ok bool
		view, anchor, ok = strings.Cut(*cursor, ".")
		if !ok || !analyzer.ValidID(view) || !analyzer.ValidID(anchor) {
			return domain.HistoryPage{}, domain.ErrCursor
		}
	}
	page := domain.HistoryPage{Items: []domain.Summary{}}
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var start int64 = 1
		if cursor == nil {
			view = analyzer.NewID()
			if _, err := tx.Exec(ctx, `INSERT INTO report.history_views(id,owner_id,created_at) VALUES ($1,$2,now())`, view, owner); err != nil {
				return err
			}
			// A single statement freezes membership and tie order, including when
			// another publication with an earlier completion timestamp commits later.
			if _, err := tx.Exec(ctx, `INSERT INTO report.history_view_items(view_id,position,report_id)
				SELECT $1,row_number() OVER (ORDER BY completed_at DESC,id ASC),id
				FROM report.reports WHERE owner_id=$2`, view, owner); err != nil {
				return err
			}
		} else {
			err := tx.QueryRow(ctx, `SELECT i.position FROM report.history_view_items i
				JOIN report.history_views v ON v.id=i.view_id
				WHERE v.id=$1 AND v.owner_id=$2 AND i.report_id=$3`, view, owner, anchor).Scan(&start)
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrCursor
			}
			if err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT r.id::text,r.payload->'repository',r.completed_at,r.overall_score::float8,
			((r.payload#>>'{coverage,calculated}')::int < (r.payload#>>'{coverage,total}')::int
			OR EXISTS (SELECT FROM jsonb_array_elements(r.payload->'sources') s WHERE s->>'status' <> 'complete'))
			FROM report.history_view_items i JOIN report.reports r ON r.id=i.report_id
			WHERE i.view_id=$1 AND i.position >= $2 AND r.owner_id=$3 ORDER BY i.position LIMIT $4`,
			view, start, owner, domain.PageSize+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item domain.Summary
			var repository []byte
			if err := rows.Scan(&item.ReportID, &repository, &item.CompletedAt, &item.OverallScore, &item.Partial); err != nil {
				return err
			}
			if len(page.Items) == domain.PageSize {
				next := view + "." + item.ReportID
				page.NextCursor = &next
				break
			}
			if err := json.Unmarshal(repository, &item.Repository); err != nil {
				return err
			}
			item.CompletedAt = item.CompletedAt.UTC()
			page.Items = append(page.Items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return domain.HistoryPage{}, err
	}
	return page, nil
}
