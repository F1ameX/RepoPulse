package grpc

import (
	"context"
	"errors"
	"time"

	models "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/F1ameX/RepoPulse/project/backend/internal/pkg/adapter/grpcfreshness"
	"github.com/F1ameX/RepoPulse/project/backend/internal/pkg/grpcerr"
	"github.com/F1ameX/RepoPulse/project/backend/internal/report/domain"
	common "github.com/F1ameX/RepoPulse/project/backend/pkg/proto/common/v1"
	wire "github.com/F1ameX/RepoPulse/project/backend/pkg/proto/report/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Reports interface {
	GetReport(context.Context, domain.VerifiedContext, string) (domain.Report, error)
}

type ReusableReports interface {
	FindReusableReport(context.Context, domain.VerifiedContext, models.FreshnessKey) (domain.Report, error)
}

type Server struct {
	wire.UnimplementedReportServiceServer
	reports Reports
}

func NewServer(reports Reports) *Server { return &Server{reports: reports} }

func (s *Server) ListReports(context.Context, *wire.ListReportsQuery) (*wire.HistoryPage, error) {
	return nil, grpcerr.NotImplemented()
}

func (s *Server) FindReusableReport(ctx context.Context, request *wire.ReusableReportQuery) (*wire.ReusableReportResult, error) {
	verified, err := verifiedContext(request.GetContext())
	if err != nil {
		return nil, err
	}
	key, err := grpcfreshness.Decode(request.GetKey())
	if err != nil {
		return nil, grpcerr.New(codes.InvalidArgument, "VALIDATION_FAILED", "Некорректный ключ актуальности")
	}
	reports, ok := s.reports.(ReusableReports)
	if !ok {
		return &wire.ReusableReportResult{}, nil
	}
	report, err := reports.FindReusableReport(ctx, verified, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return &wire.ReusableReportResult{}, nil
	case errors.Is(err, models.ErrSessionRequired), errors.Is(err, models.ErrSessionExpired):
		return nil, grpcerr.New(codes.Unauthenticated, "SESSION_EXPIRED", "Срок действия сессии истёк")
	case err != nil:
		return nil, err
	}
	return &wire.ReusableReportResult{Report: toReport(report)}, nil
}

func (s *Server) GetReport(ctx context.Context, request *wire.GetReportQuery) (*wire.Report, error) {
	verified, err := verifiedContext(request.GetContext())
	if err != nil {
		return nil, err
	}
	report, err := s.reports.GetReport(ctx, verified, request.GetReportId())
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil, grpcerr.New(codes.NotFound, "REPORT_NOT_FOUND", "Отчёт недоступен")
	case errors.Is(err, models.ErrSessionRequired), errors.Is(err, models.ErrSessionExpired):
		return nil, grpcerr.New(codes.Unauthenticated, "SESSION_EXPIRED", "Срок действия сессии истёк")
	case err != nil:
		return nil, err
	}
	return toReport(report), nil
}

func verifiedContext(value *common.VerifiedContext) (domain.VerifiedContext, error) {
	if value == nil {
		return domain.VerifiedContext{}, nil
	}
	if (value.AccountExpiresAt != nil && value.AccountExpiresAt.CheckValid() != nil) ||
		(value.GuestExpiresAt != nil && value.GuestExpiresAt.CheckValid() != nil) {
		return domain.VerifiedContext{}, grpcerr.New(codes.Unauthenticated, "SESSION_REQUIRED", "Нужна действующая сессия")
	}
	return domain.VerifiedContext{UserID: value.UserId, GuestSessionID: value.GuestSessionId,
		AccountExpiresAt: fromTimestamp(value.AccountExpiresAt), GuestExpiresAt: fromTimestamp(value.GuestExpiresAt)}, nil
}

func fromTimestamp(value *timestamppb.Timestamp) *time.Time {
	if value == nil {
		return nil
	}
	at := value.AsTime().UTC()
	return &at
}
