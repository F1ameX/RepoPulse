import type { Explanation } from '@/types';
import styles from './Analysis.module.css';
import { cleanup } from '@testing-library/react';
import { afterEach } from 'vitest';

afterEach(() => {
  cleanup();
});

const FALLBACK_REASON_LABELS: Record<string, string> = {
  ai_unavailable: 'AI-сервис недоступен',
  ai_timeout: 'AI-сервис не ответил вовремя',
  ai_invalid_response: 'Ответ AI не прошёл проверку',
  ai_not_configured: 'AI-сервис не настроен',
};

export function RecommendationExplanation({ explanation }: { explanation: Explanation }) {
  const modeLabel =
    explanation.mode === 'ai_catalog_selection'
      ? 'Формулировка выбрана с помощью AI'
      : 'Использовано стандартное объяснение';

  const fallbackReason =
    explanation.mode === 'deterministic_fallback' && explanation.fallback_reason
      ? FALLBACK_REASON_LABELS[explanation.fallback_reason]
      : undefined;

  return (
    <p className={styles.hint} aria-label="Режим объяснения рекомендаций">
      {modeLabel}
      {fallbackReason && <span> · Причина: {fallbackReason}</span>}
    </p>
  );
}
