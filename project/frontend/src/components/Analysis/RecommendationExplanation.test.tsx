import { render, screen, cleanup } from '@testing-library/react';
import { expect, it, afterEach } from 'vitest';
import type { Explanation } from '@/types';
import { RecommendationExplanation } from './RecommendationExplanation';

afterEach(() => {
  cleanup();
});

const explanation: Explanation = {
  mode: 'deterministic_fallback',
  fallback_reason: null,
  model: null,
  catalog_version: 'catalog-1',
  schema_version: 'schema-1',
  prompt_version: 'prompt-1',
};

it('labels an AI catalog selection without claiming that AI changed the recommendation action', () => {
  render(
    <RecommendationExplanation
      explanation={{ ...explanation, mode: 'ai_catalog_selection', fallback_reason: null }}
    />,
  );
  expect(screen.getByText('Формулировка выбрана с помощью AI')).toBeTruthy();
});

it.each([
  ['ai_unavailable', 'AI-сервис недоступен'],
  ['ai_timeout', 'AI-сервис не ответил вовремя'],
  ['ai_invalid_response', 'Ответ AI не прошёл проверку'],
  ['ai_not_configured', 'AI-сервис не настроен'],
] as const)('shows a safe reason for %s', (reason, label) => {
  render(<RecommendationExplanation explanation={{ ...explanation, fallback_reason: reason }} />);
  expect(screen.getByText('Использовано стандартное объяснение')).toBeTruthy();
  expect(screen.getByText('Причина').nextElementSibling?.textContent).toBe(label);
});

it('does not expose an unknown backend reason or raw diagnostic text', () => {
  render(
    <RecommendationExplanation
      explanation={{ ...explanation, fallback_reason: 'internal-stack-trace' }}
    />,
  );
  expect(screen.getByText('Использовано стандартное объяснение')).toBeTruthy();
  expect(screen.queryByText(/internal-stack-trace/)).toBeNull();
});
