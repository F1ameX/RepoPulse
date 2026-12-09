import type { Coverage, Reason } from '@/types';

export function formatReportSentence(value?: string): string {
  const text = value?.trim() ?? '';
  return text && !/[.!?…][»”’"')\]]*$/u.test(text) ? text + '.' : text;
}

export function formatReportReason(reason: Reason | null | undefined): string {
  return [formatReportSentence(reason?.message), formatReportSentence(reason?.cannot_conclude)]
    .filter(Boolean)
    .join(' ');
}

export function formatReportExplanation(value: string): string {
  if (
    value.startsWith('Частота по собранным коммитам уже достигла порога ') &&
    value.endsWith('При любой большей частоте балл также равен 100.')
  ) {
    return 'Собранных коммитов достаточно для 100 баллов по частоте.';
  }

  return value.replace(/, ниже порога \d+(?:[.,]\d+)?\.$/u, '.');
}

export function isReportScore(value: unknown): value is number | null {
  return (
    value === null ||
    (typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= 100)
  );
}

export function isReportCoverage(value: unknown, total: number): value is Coverage {
  if (!value || typeof value !== 'object') return false;
  const coverage = value as Coverage;
  return (
    coverage.total === total &&
    [coverage.calculated, coverage.partial, coverage.unavailable, coverage.not_applicable].every(
      (count) => Number.isInteger(count) && count >= 0 && count <= total,
    ) &&
    coverage.partial + coverage.unavailable + coverage.not_applicable <= total &&
    coverage.calculated + coverage.unavailable + coverage.not_applicable <= total &&
    typeof coverage.percentage === 'number' &&
    Number.isFinite(coverage.percentage) &&
    coverage.percentage >= 0 &&
    coverage.percentage <= 100
  );
}
