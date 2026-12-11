import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ContextType } from 'react';
import { Link, MemoryRouter, Route, Routes, useNavigate } from 'react-router-dom';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { AuthContext } from '@/components/Auth/AuthContext';
import { AuthProvider } from '@/components/Auth/AuthProvider';
import { clearHistoryView, readHistoryView } from '@/lib/historyView';
import { authService } from '@/services/authService';
import { ApiError } from '@/services/api';
import { repositoryService } from '@/services/repositoryService';
import type { HistoryPage as HistoryResult, ReportSummary } from '@/types';
import HistoryPage from './HistoryPage';

type AuthValue = NonNullable<ContextType<typeof AuthContext>>;
const auth: AuthValue = {
  account: { kind: 'account', login: 'maria', expires_at: '2099-01-01T00:00:00Z' },
  checking: false,
  expired: false,
  revision: 0,
  logoutState: 'idle',
  logout: async () => true,
};

function item(n: number, overrides: Partial<ReportSummary> = {}): ReportSummary {
  return {
    report_id: `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`,
    repository: {
      platform: 'github',
      github_id: String(n),
      owner: 'owner',
      name: `repo-${n}`,
      canonical_url: `https://github.com/owner/repo-${n}`,
      default_branch: 'main',
      commit_sha: 'a'.repeat(40),
    },
    completed_at: '2026-12-01T10:00:00Z',
    overall_score: 0,
    partial: false,
    ...overrides,
  };
}

function Back() {
  const navigate = useNavigate();
  return (
    <>
      <button onClick={() => navigate(-1)}>Назад к списку</button>
      <Link to="/history" state={{ restoreHistory: true }}>
        В историю
      </Link>
      <Link to="/history">Открыть историю заново</Link>
    </>
  );
}

function Harness({ value = auth }: { value?: AuthValue }) {
  return (
    <AuthContext.Provider value={value}>
      <MemoryRouter initialEntries={['/history']}>
        <Routes>
          <Route path="/history" element={<HistoryPage />} />
          <Route path="/report/:id" element={<Back />} />
        </Routes>
      </MemoryRouter>
    </AuthContext.Provider>
  );
}

beforeEach(() => {
  clearHistoryView();
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
});
afterEach(() => {
  cleanup();
  clearHistoryView();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it.each([0, 1, 20])(
  'renders %s confirmed saved reports without starting or saving analyses',
  async (count) => {
    vi.spyOn(repositoryService, 'listReports').mockResolvedValue({
      items: Array.from({ length: count }, (_, n) => item(n + 1)),
      next_cursor: null,
    });
    const create = vi.spyOn(repositoryService, 'createAnalysis');
    render(<Harness />);
    if (count) {
      const table = await screen.findByRole('table');
      expect(within(table).getAllByRole('row')).toHaveLength(count + 1);
      expect(within(table).getAllByText('0,0 / 100')).toHaveLength(count);
      expect(within(table).getAllByText('01.12.2026 10:00:00 UTC')).toHaveLength(count);
    } else await screen.findByText('У вас пока нет отчётов');
    expect(screen.queryByRole('button', { name: 'Показать ещё' })).toBeNull();
    expect(create).not.toHaveBeenCalled();
  },
);

it('keeps 20 rows after a second-page failure and retries the same cursor once without duplicates', async () => {
  const reports = Array.from({ length: 20 }, (_, n) => item(n + 1));
  const list = vi
    .spyOn(repositoryService, 'listReports')
    .mockResolvedValueOnce({ items: reports, next_cursor: 'cursor-20' })
    .mockRejectedValueOnce(new ApiError('NETWORK_ERROR', ''))
    .mockResolvedValueOnce({
      items: [item(20), item(21, { overall_score: null, partial: true })],
      next_cursor: null,
    });
  render(<Harness />);
  fireEvent.click(await screen.findByRole('button', { name: 'Показать ещё' }));
  await screen.findByText('Не удалось загрузить историю');
  expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(21);
  const retry = screen.getByRole('button', { name: 'Повторить' });
  fireEvent.click(retry);
  fireEvent.click(retry);
  await screen.findByText('owner/repo-21');
  expect(list.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, 'cursor-20', 'cursor-20']);
  expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(22);
  expect(screen.getAllByText('owner/repo-20')).toHaveLength(1);
  expect(screen.getByText('Оценка не рассчитана')).toBeTruthy();
  expect(screen.getByText('Частичные данные')).toBeTruthy();
});

it('starts a new history view on explicit refresh', async () => {
  const list = vi
    .spyOn(repositoryService, 'listReports')
    .mockResolvedValueOnce({ items: [item(1)], next_cursor: 'old-view' })
    .mockResolvedValueOnce({ items: [item(2)], next_cursor: null });
  render(<Harness />);
  await screen.findByText('owner/repo-1');
  fireEvent.click(screen.getByRole('button', { name: 'Обновить историю' }));
  await screen.findByText('owner/repo-2');
  expect(screen.queryByText('owner/repo-1')).toBeNull();
  expect(list.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, undefined]);
});

it('discovers the next page when opening history again after new reports complete', async () => {
  let finish!: (page: HistoryResult) => void;
  const list = vi
    .spyOn(repositoryService, 'listReports')
    .mockResolvedValueOnce({ items: [item(1)], next_cursor: null })
    .mockResolvedValueOnce({
      items: Array.from({ length: 20 }, (_, n) => item(n + 1)),
      next_cursor: 'cursor-20',
    })
    .mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
  render(<Harness />);
  fireEvent.click(await screen.findByRole('link', { name: 'Открыть отчёт: owner/repo-1' }));
  fireEvent.click(screen.getByRole('link', { name: 'Открыть историю заново' }));
  const more = await screen.findByRole<HTMLButtonElement>('button', { name: 'Показать ещё' });
  expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(21);
  fireEvent.click(more);
  expect(more.disabled).toBe(true);
  await act(async () => finish({ items: [item(21)], next_cursor: null }));
  expect(screen.queryByRole('button', { name: 'Показать ещё' })).toBeNull();
  expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(22);
  expect(list.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, undefined, 'cursor-20']);
});

it.each(['Назад к списку', 'В историю'])(
  'restores the accumulated list, cursor and scroll position through %s',
  async (returnLabel) => {
    const list = vi
      .spyOn(repositoryService, 'listReports')
      .mockResolvedValueOnce({ items: [item(1)], next_cursor: 'next' })
      .mockResolvedValueOnce({ items: [item(2)], next_cursor: null });
    render(<Harness />);
    const link = await screen.findByRole('link', { name: 'Открыть отчёт: owner/repo-1' });
    vi.spyOn(window, 'scrollY', 'get').mockReturnValue(540);
    fireEvent.click(link);
    fireEvent.click(screen.getByText(returnLabel));
    await screen.findByText('owner/repo-1');
    expect(list).toHaveBeenCalledTimes(1);
    expect(window.scrollTo).toHaveBeenCalledWith(0, 540);
    fireEvent.click(screen.getByRole('button', { name: 'Показать ещё' }));
    await screen.findByText('owner/repo-2');
    expect(list.mock.calls[1][0]).toBe('next');
  },
);

it('ignores a late response of the previous account even if the request ignores abort', async () => {
  let finish!: (value: HistoryResult) => void;
  vi.spyOn(repositoryService, 'listReports')
    .mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    )
    .mockResolvedValueOnce({ items: [item(2)], next_cursor: null });
  const app = render(<Harness />);
  app.rerender(
    <Harness value={{ ...auth, revision: 1, account: { ...auth.account!, login: 'stepan' } }} />,
  );
  await screen.findByText('owner/repo-2');
  await act(async () => finish({ items: [item(1)], next_cursor: null }));
  expect(screen.queryByText('owner/repo-1')).toBeNull();
  expect(screen.queryByRole('heading', { name: 'maria' })).toBeNull();
});

it('removes loaded rows and login when the account expires', async () => {
  vi.spyOn(repositoryService, 'listReports').mockResolvedValue({
    items: [item(1)],
    next_cursor: null,
  });
  const app = render(<Harness />);
  await screen.findByText('owner/repo-1');
  app.rerender(<Harness value={{ ...auth, account: null, expired: true, revision: 1 }} />);
  expect(screen.queryByText('owner/repo-1')).toBeNull();
  expect(screen.queryByRole('heading', { name: 'maria' })).toBeNull();
  expect(screen.getByText('Сессия истекла. Войдите снова')).toBeTruthy();
});

it('hides all rows after a session error while loading the next portion', async () => {
  vi.spyOn(repositoryService, 'listReports')
    .mockResolvedValueOnce({ items: [item(1)], next_cursor: 'next' })
    .mockRejectedValueOnce(new ApiError('SESSION_EXPIRED', ''));
  render(<Harness />);
  fireEvent.click(await screen.findByRole('button', { name: 'Показать ещё' }));
  await screen.findByText('Сессия истекла. Войдите снова');
  expect(screen.queryByText('owner/repo-1')).toBeNull();
  expect(screen.queryByRole('heading', { name: 'maria' })).toBeNull();
});

it('does not request history for a guest and offers sign in', () => {
  const list = vi.spyOn(repositoryService, 'listReports');
  render(<Harness value={{ ...auth, account: null }} />);
  expect(screen.getByText('Войдите, чтобы открыть историю отчётов')).toBeTruthy();
  expect(list).not.toHaveBeenCalled();
});

it('retries an initial read error without presenting it as an empty history', async () => {
  vi.spyOn(repositoryService, 'listReports')
    .mockRejectedValueOnce(new ApiError('NETWORK_ERROR', ''))
    .mockResolvedValueOnce({ items: [], next_cursor: null });
  render(<Harness />);
  await screen.findByText('Не удалось загрузить историю');
  expect(screen.queryByText('У вас пока нет отчётов')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Повторить' }));
  await waitFor(() => expect(screen.getByText('У вас пока нет отчётов')).toBeTruthy());
});

it('clears history and its cached view at the session deadline even without a new server response', async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-12-03T00:00:00Z'));
  const account = { ...auth.account!, expires_at: '2026-12-03T00:00:01Z' };
  vi.spyOn(authService, 'getSessionContext')
    .mockResolvedValueOnce({ account, guest: null })
    .mockImplementation(() => new Promise(() => {}));
  vi.spyOn(repositoryService, 'listReports').mockResolvedValue({
    items: [item(1)],
    next_cursor: null,
  });
  await act(async () => {
    render(
      <MemoryRouter>
        <AuthProvider>
          <HistoryPage />
        </AuthProvider>
      </MemoryRouter>,
    );
  });
  expect(screen.getByText('owner/repo-1')).toBeTruthy();
  expect(readHistoryView(JSON.stringify([account, 0]))).not.toBeNull();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1000);
  });
  expect(screen.queryByText('owner/repo-1')).toBeNull();
  expect(readHistoryView(JSON.stringify([account, 0]))).toBeNull();
});

it('keeps the current rows when refreshing history fails and retries from the first page', async () => {
  const list = vi
    .spyOn(repositoryService, 'listReports')
    .mockResolvedValueOnce({ items: [item(1)], next_cursor: 'cursor-2' })
    .mockRejectedValueOnce(new ApiError('NETWORK_ERROR', ''))
    .mockResolvedValueOnce({ items: [item(2)], next_cursor: null });
  render(<Harness />);
  await screen.findByText('owner/repo-1');
  fireEvent.click(screen.getByRole('button', { name: 'Обновить историю' }));
  await screen.findByText('Не удалось загрузить историю');
  expect(screen.getByText('owner/repo-1')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Повторить' }));
  await screen.findByText('owner/repo-2');
  expect(screen.queryByText('owner/repo-1')).toBeNull();
  expect(list.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, undefined, undefined]);
});
