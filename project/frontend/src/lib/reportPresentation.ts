import type { Coverage, DataSource, Reason } from '@/types';

const SOURCE_NAME_LABELS: Readonly<Record<DataSource, string>> = {
  git: 'Git',
  github: 'GitHub',
  osv: 'OSV',
};

export function formatSourceName(source: DataSource): string {
  return Object.hasOwn(SOURCE_NAME_LABELS, source) ? SOURCE_NAME_LABELS[source] : source;
}

const SOURCE_SCOPE_LABELS: Readonly<Record<string, string>> = {
  refs: 'Ветки и теги',
  tree: 'Файлы основной ветки',
  history: 'История веток и тегов',
  activity_history: 'История основной ветки',
  activity_last_commit: 'Последний коммит основной ветки',
  secret_history: 'Поиск секретов в истории',
  sast_workflows: 'Настройки статического анализа',
  actions: 'Запуски GitHub Actions',
  branch_rules: 'Правила основной ветки',
  dependencies: 'Зависимости',
  dependencies_npm: 'Зависимости npm',
  dependencies_maven: 'Зависимости Maven',
  dependencies_go: 'Зависимости Go',
  osv: 'OSV',
};

export function formatSourceScope(scope: string): string {
  // The reason after "/" already appears separately in the report.
  const [baseScope] = scope.split('/', 1);
  return Object.hasOwn(SOURCE_SCOPE_LABELS, baseScope)
    ? SOURCE_SCOPE_LABELS[baseScope]
    : scope.replace(/_+/g, ' ');
}

export function formatReportSentence(value?: string): string {
  const text = typeof value === 'string' ? value.trim() : '';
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
