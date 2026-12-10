import { cleanup, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, it } from 'vitest';
import AnalysisStatusPage from './AnalysisPages/AnalysisStatusPage';
import ErrorPage from './ErrorPages/ErrorPage';

afterEach(cleanup);

it('invalid analysis UUID shows a safe denial', () => {
  render(
    <MemoryRouter initialEntries={['/analysis/not-a-uuid']}>
      <AnalysisStatusPage />
    </MemoryRouter>,
  );
  expect(screen.getByRole('alert').textContent).toContain('Анализ недоступен');
  expect(screen.getByRole('link', { name: 'Новый анализ' }).getAttribute('href')).toBe('/');
  expect(screen.queryByText(/выполняется|завершён/)).toBeNull();
});

it('ErrorPage offers safe recovery', () => {
  render(
    <MemoryRouter>
      <ErrorPage />
    </MemoryRouter>,
  );
  expect(screen.getByRole('alert').textContent).toContain('Не удалось открыть страницу');
});
