import { readFileSync } from 'node:fs';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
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

it('asks for login before disclosing the result of an invalid report ID', async () => {
  vi.mocked(authService.getSessionContext).mockResolvedValue({ account: null, guest: null });
  const get = vi.spyOn(repositoryService, 'getReport');
  renderAt('/report/not-a-uuid');
  await screen.findByText('Войдите, чтобы открыть отчёт');
  expect(screen.getByRole('link', { name: 'Войти' }).getAttribute('href')).toBe('/login');
  expect(get).not.toHaveBeenCalled();
});

it('renders the fetched report', async () => {
  vi.spyOn(repositoryService, 'getReport').mockResolvedValue(report);
  renderAt(`/report/${R1}`);
  // Ищем уникальное поле "Анализ:" — owner/repo встречается и в заголовке, и в dd,
  // и в ссылке, поэтому по нему getByText падает на multiple.
  await screen.findByText(A1);
  expect(screen.getByRole('region', { name: 'Шапка отчёта' })).toBeTruthy();
});

it('returns from a recommendation link and a section jump in reverse order', async () => {
  const fixture = JSON.parse(readFileSync('../../contracts/examples/report-partial.json', 'utf8'));
  vi.spyOn(repositoryService, 'getReport').mockResolvedValue({ ...fixture, report_id: R1 });
  let scrollY = 0;
  vi.spyOn(window, 'scrollY', 'get').mockImplementation(() => scrollY);
  const scrollTo = vi
    .spyOn(window, 'scrollTo')
    .mockImplementation((options: ScrollToOptions | number) => {
      if (typeof options === 'object') scrollY = options.top ?? scrollY;
    });
  renderAt(`/report/${R1}`);

  const security = within(await screen.findByRole('region', { name: 'Категория: Безопасность' }));
  expect(security.queryByText('Версия правил поиска секретов:')).toBeNull();
  expect(security.queryByText(fixture.versions.secret_rules)).toBeNull();
  const header = within(screen.getByRole('region', { name: 'Шапка отчёта' }));
  expect(header.getByText('Правила поиска секретов:').nextElementSibling?.textContent).toBe(
    fixture.versions.secret_rules,
  );
  const nav = await screen.findByRole('navigation', { name: 'Разделы отчёта' });
  const sectionLink = within(nav).getByRole('link', { name: 'Рекомендации' });
  vi.spyOn(sectionLink, 'getBoundingClientRect').mockImplementation(
    () => new DOMRect(0, 130 - scrollY, 100, 20),
  );
  const recommendations = screen.getByRole('region', { name: 'Рекомендации' });
  const findingLink = within(recommendations).getByRole('link', { name: 'Показать основание' });
  let findingLinkTop = 1050;
  vi.spyOn(findingLink, 'getBoundingClientRect').mockImplementation(
    () => new DOMRect(0, findingLinkTop - scrollY, 100, 20),
  );
  const returnLabel = 'Вернуться к предыдущему месту';
  expect(screen.queryByRole('button', { name: returnLabel })).toBeNull();

  fireEvent.click(sectionLink);
  scrollY = 950;
  fireEvent.scroll(window);
  fireEvent.click(findingLink);
  scrollY = 650;
  findingLinkTop += 100;
  fireEvent.scroll(window);

  const back = await screen.findByRole('button', { name: returnLabel });
  fireEvent.click(back);
  expect(scrollTo).toHaveBeenLastCalledWith({ top: 1050 });
  expect(document.activeElement).toBe(findingLink);
  fireEvent.scroll(window);
  fireEvent.click(back);
  expect(scrollTo).toHaveBeenLastCalledWith({ top: 0 });
  expect(document.activeElement).toBe(sectionLink);
  expect(screen.queryByRole('button', { name: returnLabel })).toBeNull();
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
  expect(activity.queryByText('Порог:')).toBeNull();
  expect(activity.queryByText('Версия методики:')).toBeNull();
  expect(activity.queryByText(/Сохранённое правило/)).toBeNull();
  const header = within(screen.getByRole('region', { name: 'Шапка отчёта' }));
  expect(header.getByText('Методика:').nextElementSibling?.textContent).toBe('v1');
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
    `repopulse.pending-submission:/report/${R1}`,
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

it('retries reading the same saved report ID without starting an analysis', async () => {
  const get = vi
    .spyOn(repositoryService, 'getReport')
    .mockRejectedValueOnce(new ApiError('NETWORK_ERROR', ''))
    .mockResolvedValueOnce(report);
  const create = vi.spyOn(repositoryService, 'createAnalysis');
  renderAt(`/report/${R1}`);
  fireEvent.click(await screen.findByRole('button', { name: 'Повторить загрузку' }));
  await screen.findByText(A1);
  expect(get.mock.calls.map(([id]) => id)).toEqual([R1, R1]);
  expect(screen.getByText('29.10.2026 10:00:00 UTC')).toBeTruthy();
  expect(create).not.toHaveBeenCalled();
});

it('offers a guest login with the denied report as the return target without showing metadata', async () => {
  vi.spyOn(repositoryService, 'getReport').mockRejectedValue(new ApiError('REPORT_NOT_FOUND', ''));
  function LoginTarget() {
    return <p>{useLocation().state?.returnTo}</p>;
  }
  render(
    <MemoryRouter initialEntries={[`/report/${R1}`]}>
      <Routes>
        <Route path="/report/:id" element={<ReportPage />} />
        <Route path="/login" element={<LoginTarget />} />
      </Routes>
    </MemoryRouter>,
  );
  await screen.findByText('Войдите, чтобы открыть отчёт');
  expect(screen.getByRole('link', { name: 'Войти' }).getAttribute('href')).toBe('/login');
  expect(screen.queryByText(A1)).toBeNull();
  expect(screen.queryByRole('region', { name: 'Шапка отчёта' })).toBeNull();
  fireEvent.click(screen.getByRole('link', { name: 'Войти' }));
  expect(screen.getByText(`/report/${R1}`)).toBeTruthy();
});
