import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { authService } from '@/services/authService';
import { ApiError } from '@/services/api';
import { repositoryService } from '@/services/repositoryService';
import type { Report } from '@/types';
import ReportPage from './ReportPage';

const A1 = '6f4a2b18-7c93-4e51-9d20-83a6c0b145ef';
const R1 = 'a1b2c3d4-1111-2222-3333-444444444444';
const guest = { kind: 'guest' as const, login: null, expires_at: '2099-01-01T00:00:00Z' };

const report: Report = {
  report_id: R1,
  analysis_id: A1,
  snapshot_id: 'snap-1',
  repository: {
    platform: 'github',
    github_id: '1',
    owner: 'owner',
    name: 'repo',
    canonical_url: 'https://github.com/owner/repo',
    default_branch: null,
    commit_sha: null,
  },
  assessment_at: '2026-10-29T09:00:00Z',
  window: { from: '2026-06-11T09:00:00Z', until: '2026-10-29T09:00:00Z' },
  completed_at: '2026-10-29T10:00:00Z',
  versions: {
    schema: 'v1',
    methodology: 'v1',
    scoring_config: 'v1',
    collector_profile: 'v1',
    secret_rules: 'v1',
    recommendation_catalog: 'v1',
    explanation_schema: 'v1',
    prompt: 'v1',
  },
  overall_score: null,
  overall_reason: null,
  summary: '',
  coverage: {
    calculated: 0,
    total: 0,
    percentage: 0,
    partial: 0,
    unavailable: 0,
    not_applicable: 0,
  },
  categories: [],
  sources: [],
  dependencies: [],
  findings: [],
  recommendations: [],
  explanation: {
    mode: 'deterministic_fallback',
    fallback_reason: null,
    model: null,
    catalog_version: 'v1',
    schema_version: 'v1',
    prompt_version: 'v1',
  },
};

const renderAt = (path: string) =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/report/:id" element={<ReportPage />} />
      </Routes>
    </MemoryRouter>,
  );

beforeEach(() => {
  sessionStorage.clear();
  vi.spyOn(authService, 'getSessionContext').mockResolvedValue({ account: null, guest });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it('invalid UUID → «Отчёт недоступен»', () => {
  renderAt('/report/not-a-uuid');
  expect(screen.getByRole('alert').textContent).toContain('Отчёт недоступен');
  expect(screen.getByRole('link', { name: 'Новый анализ' }).getAttribute('href')).toBe('/');
});

it('renders the fetched report', async () => {
  vi.spyOn(repositoryService, 'getReport').mockResolvedValue(report);
  renderAt(`/report/${R1}`);
  // Ищем уникальное поле "Анализ:" — owner/repo встречается и в заголовке, и в dd,
  // и в ссылке, поэтому по нему getByText падает на multiple.
  await screen.findByText(A1);
  expect(screen.getByRole('region', { name: 'Шапка отчёта' })).toBeTruthy();
});

it('renders saved activity on a direct report visit and reload without starting an analysis', async () => {
  const getReport = vi.spyOn(repositoryService, 'getReport').mockResolvedValue({
    ...report,
    categories: [
      {
        id: 'activity',
        score: 37.5,
        status: 'complete',
        reason: null,
        coverage: { ...report.coverage, calculated: 3, total: 3 },
        effective_weight: null,
        explanation: '',
        metrics: [
          ...(['ACT_COMMIT_FREQ', 'ACT_DAYS_SINCE_LAST', 'ACT_TREND'] as const).map((id) => ({
            input: {
              id,
              raw_value: id === 'ACT_COMMIT_FREQ' ? 0 : 1,
              unit: 'commits_per_week',
              status: 'complete' as const,
              reason: null,
              window: report.window,
              sample: {
                collected: 0,
                total: 0,
                numerator: 0,
                denominator: 20,
                excluded: null,
                excluded_reason: null,
              },
              series: [],
              evidence: [],
              evidence_limited: false,
              evidence_total: 0,
              observed_at: null,
              exclusions: [],
            },
            normalized_score: id === 'ACT_COMMIT_FREQ' ? 37.5 : 40,
            rule: 'Сохранённое правило',
            rule_version: 'v1',
            threshold: 50,
            explanation: '',
          })),
        ],
      },
    ],
  });
  const createAnalysis = vi.spyOn(repositoryService, 'createAnalysis');
  const path = `/report/${R1}`;
  const first = renderAt(path);
  await screen.findByRole('heading', { name: 'Активность и регулярность' });
  first.unmount();
  renderAt(path);
  const activity = within(
    await screen.findByRole('region', { name: 'Категория: Активность и регулярность' }),
  );
  expect(activity.getByText('0,00')).toBeTruthy();
  expect(activity.getAllByText('37,5')).toHaveLength(2);
  expect(activity.getByText(/коммитов: 0, недель: 20/)).toBeTruthy();
  expect(activity.getAllByText('Порог:')[0]?.parentElement?.textContent).toContain('50');
  expect(activity.getAllByText('Версия методики:')[0]?.parentElement?.textContent).toContain('v1');
  expect(activity.queryByText('Сохранённое правило')).toBeNull();
  expect(getReport).toHaveBeenCalledTimes(2);
  expect(createAnalysis).not.toHaveBeenCalled();
});

it('N07: shows "Не удалось загрузить отчёт" with retry', async () => {
  const { ApiError } = await import('@/services/api');
  vi.spyOn(repositoryService, 'getReport').mockRejectedValue(new ApiError('INTERNAL_ERROR', ''));
  renderAt(`/report/${R1}`);
  await screen.findByText('Не удалось загрузить отчёт');
  expect(screen.getByRole('button', { name: 'Повторить загрузку' })).toBeTruthy();
});


it('FR-03: starts a new explicit submission and keeps the previous report visible on failure', async () => {
  vi.spyOn(repositoryService, 'getReport').mockResolvedValue(report);
  const validate = vi.spyOn(repositoryService, 'validateRepository').mockResolvedValue({
    repository: report.repository,
    moved_from: null,
  });
  const create = vi
    .spyOn(repositoryService, 'createAnalysis')
    .mockRejectedValue(new ApiError('ANALYSIS_FAILED', ''));
  renderAt(`/report/${R1}`);

  await screen.findByText(A1);
  fireEvent.click(screen.getByRole('button', { name: 'Проверить снова' }));

  await screen.findByRole('button', { name: 'Повторить анализ' });
  expect(validate).toHaveBeenCalledOnce();
  expect(create).toHaveBeenCalledOnce();
  expect(create.mock.calls[0][0].request_id).toMatch(
    /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i,
  );
  expect(screen.getByRole('region', { name: 'Шапка отчёта' })).toBeTruthy();
  expect(screen.getByText('29.10.2026 10:00:00 UTC')).toBeTruthy();
  expect(screen.getByText('Анализ завершился ошибкой. Запустите его заново.')).toBeTruthy();
});

it('FR-03: loading a report or revisiting it does not automatically create an analysis', async () => {
  vi.spyOn(repositoryService, 'getReport').mockResolvedValue(report);
  const create = vi.spyOn(repositoryService, 'createAnalysis');
  const first = renderAt(`/report/${R1}`);
  await screen.findByText(A1);
  first.unmount();

  renderAt(`/report/${R1}`);
  await screen.findByText(A1);
  expect(create).not.toHaveBeenCalled();
});


it('FR-03: restores an uncertain submission after F5 without sending it automatically', async () => {
  vi.spyOn(repositoryService, 'getReport').mockResolvedValue(report);
  const create = vi.spyOn(repositoryService, 'createAnalysis');
  const requestId = '00000000-0000-4000-8000-000000000123';
  sessionStorage.setItem(
    'repopulse.pending-submission',
    JSON.stringify({
      requestId,
      url: report.repository.canonical_url,
      context: JSON.stringify({ account: null, guest }),
    }),
  );

  renderAt(`/report/${R1}`);
  await screen.findByText(A1);
  await screen.findByRole('button', { name: 'Повторить отправку' });

  expect(create).not.toHaveBeenCalled();
  expect(screen.getByRole('region', { name: 'Шапка отчёта' })).toBeTruthy();
});
