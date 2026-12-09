package app

import (
	"context"
	"errors"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/gigachat"
	gitreader "github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/git"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/github"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/osv"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/repository"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/activity"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/ci"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/explanation"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/scoring"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/snapshot"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/storage"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
)

func githubClient() *github.Client {
	// A reused connection can make net/http silently replay a GET. Use fresh
	// connections so the collector controls all retries under its budget.
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}
	return github.NewClient(&http.Client{Transport: transport}, os.Getenv("GITHUB_TOKEN"))
}

func newActivityProcessor(engine *scoring.Engine) *activity.Processor {
	return activity.NewProcessorWithSources(engine, ci.Collector{Reader: githubClient()}, osv.NewClient(nil))
}

func newInputProcessor(collectors []snapshot.Collector, calculator snapshot.Calculator) *snapshot.Processor {
	all := append([]snapshot.Collector{}, collectors...)
	all = append(all, snapshot.NewCICollector(githubClient()))
	return snapshot.NewProcessorWithOSV(all, calculator, osv.NewClient(nil))
}

// openRepository checks the shared schema; Compose or the developer applies
// migrations before starting the service.
func openRepository(ctx context.Context, cfg Config) (*repository.Postgres, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.DatabaseTimeout)
	defer cancel()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, errors.New("invalid analyzer database configuration")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		// Do not return driver parse/connection errors which can contain a DSN.
		return nil, nil, errors.New("analyzer database is unavailable")
	}
	var migrated bool
	err = pool.QueryRow(ctx, `SELECT to_regclass('auth.principals') IS NOT NULL
		AND to_regclass('analyzer.submissions') IS NOT NULL
		AND to_regclass('analyzer.analyses') IS NOT NULL
		AND to_regclass('analyzer.snapshots') IS NOT NULL
		AND to_regclass('analyzer.snapshot_dependencies') IS NOT NULL
		AND to_regclass('analyzer.snapshot_vulnerabilities') IS NOT NULL
		AND to_regclass('report.reports') IS NOT NULL`).Scan(&migrated)
	if err != nil || !migrated {
		pool.Close()
		return nil, nil, errors.New("apply auth/analyzer/report migrations before opening analysis storage")
	}
	return repository.NewPostgres(pool), pool.Close, nil
}

func OpenStorage(ctx context.Context, cfg Config) (*storage.Service, func(), error) {
	repo, close, err := openRepository(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	return storage.NewService(repo), close, nil
}

func OpenWorker(ctx context.Context, cfg Config, processor worker.Processor) (*worker.Service, func(), error) {
	return openWorkerWithCatalog(ctx, cfg, processor, explanation.RecommendationCatalog{})
}

func openWorkerWithCatalog(ctx context.Context, cfg Config, processor worker.Processor, catalog explanation.Catalog) (*worker.Service, func(), error) {
	repo, closeRepository, err := openRepository(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	git, err := gitreader.NewReader(cfg.TempDirectory, gitreader.Limits{Timeout: cfg.GitTimeout, Bytes: cfg.GitMaxBytes, Paths: cfg.GitMaxPaths, Commits: cfg.GitMaxCommits})
	if err != nil {
		closeRepository()
		return nil, nil, err
	}
	provider, err := gigachat.NewClient(cfg.GigaChat, nil, repo, cfg.GigaChatAccount)
	if err != nil {
		closeRepository()
		return nil, nil, err
	}
	refreshCtx, stopRefresh := context.WithCancel(ctx)
	refreshed := make(chan struct{})
	go func() { defer close(refreshed); provider.RunTokenRefresh(refreshCtx) }()
	cleanup := func() { stopRefresh(); <-refreshed; closeRepository() }
	wrapped := explanation.NewProcessor(processor, provider, catalog)
	return worker.NewService(repo, git, wrapped, storage.NewService(repo), cfg.AnalysisTimeout), cleanup, nil
}
