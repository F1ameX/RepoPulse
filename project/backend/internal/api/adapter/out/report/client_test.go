package report

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"reflect"
	"testing"
	"time"

	models "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	apidomain "github.com/F1ameX/RepoPulse/project/backend/internal/api/domain"
	"github.com/F1ameX/RepoPulse/project/backend/internal/pkg/grpcerr"
	incoming "github.com/F1ameX/RepoPulse/project/backend/internal/report/adapter/in/grpc"
	reportapp "github.com/F1ameX/RepoPulse/project/backend/internal/report/application/report"
	history "github.com/F1ameX/RepoPulse/project/backend/internal/report/domain"
	wire "github.com/F1ameX/RepoPulse/project/backend/pkg/proto/report/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type published struct{ report models.Report }

func (p published) ListReports(context.Context, models.VerifiedContext, *string) (history.HistoryPage, error) {
	return history.HistoryPage{}, errors.New("unexpected history request")
}

func (p published) GetReport(context.Context, models.VerifiedContext, string) (models.Report, error) {
	return p.report, nil
}

func TestBinaryReportRoundTripPreservesAllContractFields(t *testing.T) {
	for _, name := range []string{"report-zero.json", "report-null.json", "report-partial.json"} {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile("../../../../../../../contracts/examples/" + name)
			if err != nil {
				t.Fatal(err)
			}
			var report models.Report
			if err := json.Unmarshal(body, &report); err != nil {
				t.Fatal(err)
			}
			if name == "report-partial.json" {
				for i := range report.Categories {
					for j := range report.Categories[i].Metrics {
						metric := &report.Categories[i].Metrics[j]
						if metric.Input.ID == "ACT_TREND" {
							metric.Input.Status = "partial"
							metric.NormalizedScore = nil
							metric.SampleScore = new(0.0)
						}
					}
				}
			}
			client, stop := startReportClient(t, published{report})
			decoded, err := client.GetReport(t.Context(), models.VerifiedContext{}, report.ID)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(report)
			after, _ := json.Marshal(decoded)
			var left, right any
			_ = json.Unmarshal(before, &left)
			_ = json.Unmarshal(after, &right)
			if !reflect.DeepEqual(left, right) {
				t.Fatal("binary transport changed report fields, presence, arrays or scalar values")
			}
			stop()
			if _, err := client.GetReport(t.Context(), models.VerifiedContext{}, report.ID); !errors.Is(err, apidomain.ErrReportUnavailable) {
				t.Fatalf("outage: %v", err)
			}
		})
	}
}

func startReportClient(t *testing.T, reports incoming.Reports) (*Client, func()) {
	t.Helper()
	server := grpc.NewServer(grpc.UnaryInterceptor(grpcerr.UnaryServerInterceptor()))
	wire.RegisterReportServiceServer(server, incoming.NewServer(reports))
	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///report", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewClient(conn, time.Second), server.Stop
}

type savedReport struct {
	models.Report
	ownerID string
}

func (r savedReport) Get(context.Context, string) (models.Report, string, error) {
	return r.Report, r.ownerID, nil
}

func (savedReport) List(context.Context, string, *string) (history.HistoryPage, error) {
	return history.HistoryPage{}, errors.New("unexpected history request")
}

func TestReadLegacyReportReturnsDescriptionsAndNumericValues(t *testing.T) {
	r := savedReport{ownerID: "00000000-0000-4000-8000-000000000005"}
	body, err := os.ReadFile("../../../../../../../contracts/examples/report-zero.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &r.Report); err != nil {
		t.Fatal(err)
	}
	support := &r.Categories[1].Metrics[1]
	support.Description = ""
	support.NormalizedScore = new(66.66666666666666)
	support.Input.Sample.Numerator = new(2)
	support.Input.Sample.Denominator = new(3)
	if err := support.Input.RawValue.UnmarshalJSON([]byte("0.6666666666666666")); err != nil {
		t.Fatal(err)
	}
	days := &r.Categories[0].Metrics[1].Input
	days.Status, days.Reason = "complete", nil
	days.RawValue = models.NewIntegerScalar(0)
	r.Findings[0].Description = "Оценка подтверждённого показателя DOC_SUPPORT_SHARE — 66.66666666666666 баллов, ниже порога 100."
	r.Findings[1].Description = "Сохранённое содержательное описание."
	client, _ := startReportClient(t, reportapp.NewService(r))
	decoded, err := client.GetReport(t.Context(), models.VerifiedContext{
		GuestSessionID: &r.ownerID, GuestExpiresAt: new(time.Now().Add(time.Hour)),
	}, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Найдено 2 из 3 видов сопроводительных документов. Проверяются лицензия, инструкция для участников и кодекс поведения."; decoded.Findings[0].Description != want {
		t.Fatalf("finding description = %q", decoded.Findings[0].Description)
	}
	if decoded.Findings[1].Description != "Сохранённое содержательное описание." {
		t.Fatalf("custom description changed: %q", decoded.Findings[1].Description)
	}
	docs := decoded.Categories[1].Metrics[1]
	if docs.Description == "" || docs.NormalizedScore == nil || *docs.NormalizedScore != 66.66666666666666 {
		t.Fatalf("documentation metric lost description or score: %+v", docs)
	}
	for _, tc := range []struct {
		got  any
		want string
	}{
		{docs.Input.Sample.Numerator, "2"},
		{docs.Input.Sample.Denominator, "3"},
		{docs.Input.RawValue, "0.6666666666666666"},
		{decoded.Categories[0].Metrics[1].Input.RawValue, "0"},
	} {
		body, err := json.Marshal(tc.got)
		if err != nil || string(body) != tc.want {
			t.Fatalf("JSON numeric value = %s, %v, want %s", body, err, tc.want)
		}
	}
}
