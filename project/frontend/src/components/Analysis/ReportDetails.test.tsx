import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { Category, Dependency, Evidence, Metric, Report, SourceState } from '@/types';
import { MetricDetails } from './MetricDetails';
import { CategoryCard } from './CategoryCard';
import { CategoryList } from './CategoryList';
import { ReportLimitations } from './ReportLimitations';

afterEach(cleanup);

it('shows a shared testing explanation once and associates it with the metric', () => {
  const explanation = 'Файловый признак тестов. Тесты не запускались.';
  const metric = makeMetric({ id: 'TEST_PRESENCE' }, { explanation });
  render(
    <CategoryCard
      category={makeCategory({ id: 'testing', explanation, metrics: [metric] })}
      defaultOpen
      reportDetails
    />,
  );
  expect(screen.getAllByText(explanation)).toHaveLength(1);
  expect(document.getElementById('metric-TEST_PRESENCE')?.getAttribute('aria-describedby')).toBe(
    screen.getByText(explanation).id,
  );
});

function makeMetric(
  overrides: Partial<Metric['input']> = {},
  metricOverrides: Partial<Metric> = {},
): Metric {
  return {
    input: {
      id: 'ACT_COMMIT_FREQ',
      raw_value: 0,
      unit: 'коммитов в неделю',
      status: 'complete',
      reason: null,
      window: null,
      sample: {
        collected: 0,
        total: 0,
        numerator: 0,
        denominator: 0,
        excluded: null,
        excluded_reason: null,
      },
      series: [],
      evidence: [],
      evidence_limited: false,
      evidence_total: 0,
      observed_at: null,
      exclusions: [],
      ...overrides,
    },
    normalized_score: 0,
    rule_version: 'v1',
    rule: '',
    threshold: null,
    explanation: '',
    ...metricOverrides,
  };
}

function makeCategory(overrides: Partial<Category> = {}): Category {
  return {
    id: 'activity',
    score: null,
    status: 'unavailable',
    reason: { code: 'X', message: 'Нет данных', cannot_conclude: 'Вывод невозможен' },
    coverage: {
      calculated: 0,
      total: 0,
      percentage: 0,
      partial: 0,
      unavailable: 0,
      not_applicable: 0,
    },
    effective_weight: null,
    explanation: '',
    metrics: [],
    ...overrides,
  };
}

it('shows the backend description of what the metric measures', () => {
  const description = 'Число полных суток с последнего коммита основной ветки до момента оценки.';
  render(<MetricDetails metric={makeMetric({ id: 'ACT_DAYS_SINCE_LAST' }, { description })} />);
  expect(screen.getByText(description)).toBeTruthy();
});

it('FR-13: 0 — валидное значение, не N/A', () => {
  render(<MetricDetails metric={makeMetric({ raw_value: 0 })} />);
  expect(screen.getByText('0,00')).toBeTruthy();
  expect(screen.queryByText('N/A')).toBeNull();
});

it('shows activity from an incomplete sample without displaying a score', () => {
  const reason = {
    code: 'GIT_TIME_LIMIT',
    message: 'Исчерпан бюджет Git',
    cannot_conclude: 'Полный охват неизвестен',
  };
  const makePartial = (input: Partial<Metric['input']>) =>
    makeMetric(
      { status: 'partial', reason, ...input },
      {
        normalized_score: null,
        rule_version: 'rhs-mvp-1.2.0',
      },
    );
  const metrics = [
    makePartial({
      id: 'ACT_COMMIT_FREQ',
      raw_value: 39.827,
      unit: 'commits_per_week',
      sample: {
        ...makeMetric().input.sample,
        collected: 512,
        total: null,
        numerator: 512,
        denominator: 90,
      },
    }),
    makePartial({
      id: 'ACT_DAYS_SINCE_LAST',
      raw_value: 0,
      unit: 'days',
      observed_at: '2026-12-09T03:52:11Z',
    }),
    makePartial({ id: 'ACT_TREND', raw_value: 1.25, unit: 'ratio', series: [8, 10] }),
  ];
  render(<CategoryCard category={makeCategory({ status: 'partial', metrics })} defaultOpen />);
  expect(screen.getByText('Не менее 39,83')).toBeTruthy();
  expect(screen.getByText('Не более 0')).toBeTruthy();
  expect(screen.getByText('Самый свежий коммит в выборке:')).toBeTruthy();
  expect(screen.getByText('1,2500 по выборке')).toBeTruthy();
  expect(screen.getByText('Число коммитов по неделям:')).toBeTruthy();
  expect(screen.getByText(/дней: 90/)).toBeTruthy();
  expect(screen.getAllByText('Не рассчитан')).toHaveLength(3);
  expect(screen.queryByText('N/A')).toBeNull();
});

it('renders a zero trend score with the sample label', () => {
  const metric = makeMetric(
    {
      id: 'ACT_TREND',
      raw_value: 0,
      status: 'partial',
      series: [20, 0],
      reason: {
        code: 'GIT_TIME_LIMIT',
        message: 'Исчерпан бюджет Git',
        cannot_conclude: 'Окно неполное',
      },
    },
    { normalized_score: null, sample_score: 0 },
  );
  render(<MetricDetails metric={metric} />);
  expect(screen.getByText('Балл по выборке')).toBeTruthy();
  expect(screen.getByText('0,0')).toBeTruthy();
  expect(screen.queryByText('Не рассчитан')).toBeNull();
});

it('FR-13: false рендерится как «Не обнаружено», не N/A', () => {
  render(<MetricDetails metric={makeMetric({ id: 'TEST_PRESENCE', raw_value: false })} />);
  expect(screen.getByText('Не обнаружено')).toBeTruthy();
  expect(screen.queryByText('N/A')).toBeNull();
});

it('FR-13: неизвестная выборка не выглядит нулевой', () => {
  render(
    <MetricDetails
      metric={makeMetric({
        sample: {
          collected: null,
          total: null,
          numerator: null,
          denominator: null,
          excluded: null,
          excluded_reason: null,
        },
      })}
    />,
  );
  expect(screen.getByText(/Размер выборки неизвестен/)).toBeTruthy();
  expect(screen.queryByText(/собрано: 0/)).toBeNull();
});

it('FR-10: единица берётся из input.unit, не хардкодится', () => {
  render(<MetricDetails metric={makeMetric({ unit: 'шт/нед' })} />);
  expect(screen.getByText(/шт\/нед/)).toBeTruthy();
});

it('FR-10: unavailable + reason → N/A и оба текста причины', () => {
  render(
    <MetricDetails
      metric={makeMetric(
        {
          raw_value: null,
          status: 'unavailable',
          reason: {
            code: 'timeout',
            message: 'Знаменатель равен нулю',
            cannot_conclude: 'Полная оценка недоступна',
          },
        },
        { normalized_score: null },
      )}
    />,
  );
  expect(screen.getByText('N/A')).toBeTruthy();
  expect(screen.getByText('Не рассчитан')).toBeTruthy();
  expect(screen.getAllByText(/Знаменатель равен нулю/).length).toBeGreaterThanOrEqual(1);
  expect(screen.getAllByText(/Полная оценка недоступна/).length).toBeGreaterThanOrEqual(1);
});

it('FR-10: javascript:/userinfo/секреты — не ссылки', () => {
  const base: Evidence = {
    id: 'e1',
    source: 'git',
    kind: 'commit',
    description: 'safe',
    path: null,
    revision: null,
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: null,
  };
  render(
    <MetricDetails
      metric={makeMetric({
        raw_value: 1,
        evidence: [
          { ...base, id: 'safe', url: 'https://github.com/a/b/commit/abc' },
          { ...base, id: 'js', url: 'javascript:alert(1)' },
          { ...base, id: 'userinfo', url: 'https://github.com@evil.example/' },
          { ...base, id: 'secret', secret_match_type: 'aws_key', url: 'https://github.com/a/b' },
        ],
        evidence_limited: false,
        evidence_total: 4,
      })}
    />,
  );
  fireEvent.click(screen.getByText('Источники (4)'));
  expect(screen.getAllByRole('link', { name: '[ссылка]' })).toHaveLength(1);
  expect(screen.getAllByText(/Ссылка на источник недоступна/)).toHaveLength(2);
  expect(screen.getByText('aws_key')).toBeTruthy();
  expect(screen.queryByText('https://github.com/a/b')).toBeNull();
});

it('FR-09: карточка без балла — «Нет данных», причина и «Неизвестно»', () => {
  render(<CategoryCard category={makeCategory()} />);
  const score = screen.getByText('Балл').parentElement!;
  expect(score.textContent).toContain('Нет данных');
  expect(screen.getAllByText(/Нет данных/).length).toBeGreaterThanOrEqual(1);
  expect(screen.getByText(/Вывод невозможен/)).toBeTruthy();
  expect(screen.getByText('Неизвестно')).toBeTruthy();
});

it('FR-09: карточка с баллом, покрытием и раскрытием', () => {
  render(
    <CategoryCard
      category={makeCategory({
        score: 37.5,
        status: 'partial',
        reason: null,
        coverage: {
          calculated: 2,
          total: 3,
          percentage: 66.7,
          partial: 1,
          unavailable: 0,
          not_applicable: 0,
        },
        metrics: [makeMetric()],
      })}
      defaultOpen
    />,
  );
  expect(screen.getByText('37,5')).toBeTruthy();
  expect(screen.getByText(/рассчитано: 2 из 3/)).toBeTruthy();
  expect(screen.getByText(/66,7%/)).toBeTruthy();
  expect(screen.getByText('Показатели (1)')).toBeTruthy();
});

it('FR-09: пустая категория без раскрытия', () => {
  render(<CategoryCard category={makeCategory({ metrics: [] })} />);
  expect(screen.queryByText(/Показатели \(/)).toBeNull();
  expect(screen.getByText('Показатели отсутствуют')).toBeTruthy();
});

it('показывает категории в порядке FR-09 и ведёт от ограничения только к нужной метрике', () => {
  const reason = {
    code: 'GIT_TREE_UNAVAILABLE',
    message: 'Дерево получено частично',
    cannot_conclude: 'Полный вывод недоступен',
  };
  const test = makeMetric(
    {
      id: 'TEST_PRESENCE',
      status: 'partial',
      reason,
      raw_value: null,
      sample: { ...makeMetric().input.sample, collected: 20, total: null },
    },
    { normalized_score: null },
  );
  const reload = vi.fn();
  const report = {
    categories: [
      makeCategory({
        id: 'testing',
        status: 'partial',
        metrics: [test],
        coverage: { ...makeCategory().coverage, total: 1 },
      }),
      makeCategory({
        id: 'documentation',
        status: 'complete',
        score: 0,
        metrics: [
          makeMetric({ id: 'DOC_SUPPORT_SHARE' }),
          makeMetric({ id: 'DOC_README', raw_value: false }),
        ],
        coverage: { ...makeCategory().coverage, calculated: 2, total: 2 },
      }),
    ],
    repository: { commit_sha: null },
    sources: [
      {
        source: 'git',
        scope: 'tree',
        status: 'partial',
        reason,
        sample: test.input.sample,
        metric_ids: ['TEST_PRESENCE'],
      },
    ],
  } as unknown as Report;
  render(<CategoryList report={report} onReload={reload} />);
  const categories = within(screen.getByRole('region', { name: 'Категории отчёта' }));
  expect(
    categories.getAllByRole('heading', { level: 3 }).map(({ textContent }) => textContent),
  ).toEqual(['Активность и регулярность', 'Документация', 'Тестирование', 'Безопасность', 'CI/CD']);
  const missing = within(categories.getByRole('region', { name: 'Категория: Безопасность' }));
  fireEvent.click(missing.getByRole('button', { name: 'Повторить загрузку' }));
  expect(reload).toHaveBeenCalledOnce();
  const limitations = within(screen.getByRole('region', { name: 'Ограничения анализа' }));
  expect(limitations.getByText('Файлы основной ветки')).toBeTruthy();
  expect(limitations.getByText('Источник').nextElementSibling?.textContent).toBe('Git');
  expect(limitations.getByText('Получено 20. Полный объем неизвестен')).toBeTruthy();
  expect(limitations.queryByText(/20%/)).toBeNull();
  fireEvent.click(limitations.getByRole('link', { name: 'Тестирование Наличие тестов' }));
  const target = document.getElementById('metric-TEST_PRESENCE');
  expect(target?.closest('details')?.open).toBe(true);
  expect(document.activeElement).toBe(target);
  expect(document.getElementById('metric-DOC_README')?.closest('details')?.open).toBe(false);
});

it('FR-13: orders metric links when a source affects categories on both sides of another limitation', () => {
  const reason = {
    code: 'FILE_LIMIT',
    message: 'Получена только часть списка файлов',
    cannot_conclude: 'Полный список неизвестен',
  };
  const makeInput = (id: Metric['input']['id']) =>
    makeMetric({ id, status: 'partial', reason }).input;
  const targets = [
    { category: 'Документация', label: 'README', input: makeInput('DOC_README') },
    { category: 'Тестирование', label: 'Наличие тестов', input: makeInput('TEST_PRESENCE') },
    {
      category: 'Безопасность',
      label: 'Статический анализ безопасности',
      input: makeInput('SEC_SAST'),
    },
  ];
  const source: SourceState = {
    source: 'git',
    scope: 'tree',
    status: 'partial',
    reason,
    sample: targets[0].input.sample,
    obtained_at: null,
    fingerprint: null,
    metric_ids: ['SEC_SAST', 'DOC_README'],
  };

  render(
    <ReportLimitations
      targets={targets}
      sources={[source]}
      coverage={{
        calculated: 0,
        total: 12,
        percentage: 0,
        partial: 3,
        unavailable: 0,
        not_applicable: 0,
      }}
      incomplete={false}
    />,
  );
  const region = screen.getByRole('region', { name: 'Ограничения анализа' });
  expect(
    within(region)
      .getAllByRole('link')
      .map((link) => link.getAttribute('href')),
  ).toEqual(['#metric-DOC_README', '#metric-TEST_PRESENCE', '#metric-SEC_SAST']);
  const securityRow = within(region)
    .getByRole('link', { name: /Статический анализ безопасности/ })
    .closest('li')!;
  expect(within(securityRow).getByText('Файлы основной ветки')).toBeTruthy();
  expect(within(securityRow).getByText(`${reason.message}.`)).toBeTruthy();
});

it('FR-13: partial с причиной → причина показана рядом с баллом', () => {
  render(
    <MetricDetails
      metric={makeMetric({
        raw_value: 12,
        status: 'partial',
        reason: {
          code: 'partial_data',
          message: 'Получена часть истории',
          cannot_conclude: 'Полная оценка недоступна',
        },
      })}
    />,
  );
  expect(screen.getByText('Не менее 12,00')).toBeTruthy();
  expect(screen.getAllByText(/Получена часть истории/).length).toBeGreaterThanOrEqual(1);
  expect(screen.getAllByText(/Полная оценка недоступна/).length).toBeGreaterThanOrEqual(1);
});

it('FR-13: collected известен, total — нет → явно сказано «полный объём неизвестен»', () => {
  render(
    <MetricDetails
      metric={makeMetric({
        sample: {
          collected: 20,
          total: null,
          numerator: null,
          denominator: null,
          excluded: null,
          excluded_reason: null,
        },
      })}
    />,
  );
  const sampleLine = screen.getByText(/Выборка:/).parentElement!;
  expect(sampleLine.textContent).toContain('собрано: 20');
  expect(sampleLine.textContent).toContain('полный объём неизвестен');
});

it('shows the saved explanation without exposing scoring rules in metric details', () => {
  render(
    <MetricDetails
      metric={makeMetric(undefined, {
        rule: 'commits_in_window / weeks',
        rule_version: 'rhs-mvp-1.1.0',
        threshold: 10,
        explanation:
          'Частота по собранным коммитам уже достигла порога 10 коммитов в неделю. При любой большей частоте балл также равен 100.',
      })}
    />,
  );
  expect(screen.getByText('Собранных коммитов достаточно для 100 баллов по частоте.')).toBeTruthy();
  expect(screen.queryByText('Порог:')).toBeNull();
  expect(screen.queryByText('Версия методики:')).toBeNull();
  expect(screen.queryByText('Правило расчёта:')).toBeNull();
});

it('показывает долю и балл CI по выборке с понятными счётчиками', () => {
  const metric = makeMetric(
    {
      id: 'CI_SUCCESS_RATE',
      unit: 'ratio',
      status: 'partial',
      raw_value: 567 / 583,
      sample: {
        ...makeMetric().input.sample,
        collected: 700,
        total: null,
        numerator: 567,
        denominator: 583,
      },
      exclusions: [
        { reason: 'cancelled', count: 11 },
        { reason: 'skipped', count: 106 },
      ],
    },
    { normalized_score: null, sample_score: 97.3 },
  );
  render(<MetricDetails metric={metric} />);
  expect(screen.getByText('97,3% по выборке')).toBeTruthy();
  expect(screen.getByText('Балл по выборке')).toBeTruthy();
  expect(screen.getByText('Успешных запусков — 567 из 583')).toBeTruthy();
  expect(screen.getByText('отменено: 11, пропущено: 106')).toBeTruthy();
  expect(screen.queryByText('N/A')).toBeNull();
});

it('FR-10: CI_SUCCESS_RATE показывается процентом с одним знаком', () => {
  render(<MetricDetails metric={makeMetric({ id: 'CI_SUCCESS_RATE', raw_value: 0.75 })} />);
  expect(screen.getByText('75,0%')).toBeTruthy();
});

it('FR-10: DOC_SUPPORT_SHARE показывается процентом с одним знаком', () => {
  render(<MetricDetails metric={makeMetric({ id: 'DOC_SUPPORT_SHARE', raw_value: 0.4567 })} />);
  expect(screen.getByText('45,7%')).toBeTruthy();
});

it('FR-09: score null и все метрики not_applicable → «Неприменимо»', () => {
  render(
    <CategoryCard
      category={makeCategory({
        reason: null,
        status: 'not_applicable',
        metrics: [
          makeMetric({ status: 'not_applicable', raw_value: null }, { normalized_score: null }),
        ],
      })}
    />,
  );
  expect(screen.getByText('Неприменимо', { selector: 'header span' })).toBeTruthy();
  expect(screen.queryByText('Нет данных')).toBeNull();
});

it('FR-09: score null при наличии применимых метрик → «Нет данных»', () => {
  render(
    <CategoryCard
      category={makeCategory({ reason: null, status: 'unavailable', metrics: [makeMetric()] })}
    />,
  );
  expect(screen.getByText('Нет данных')).toBeTruthy();
  expect(screen.queryByText('Неприменимо')).toBeNull();
});

it('FR-09: category.explanation выводится в карточке', () => {
  render(
    <CategoryCard category={makeCategory({ reason: null, explanation: 'Пояснение категории' })} />,
  );
  expect(screen.getByText('Пояснение категории')).toBeTruthy();
});

it('FR-10: 0.0055 доли → 0.6% (half-up по проценту, не по сырому числу)', () => {
  render(<MetricDetails metric={makeMetric({ id: 'DOC_SUPPORT_SHARE', raw_value: 0.0055 })} />);
  expect(screen.getByText('0,6%')).toBeTruthy();
  expect(screen.queryByText('0,5%')).toBeNull();
});

it('FR-10: CI_SUCCESS_RATE тоже half-up по проценту', () => {
  render(<MetricDetails metric={makeMetric({ id: 'CI_SUCCESS_RATE', raw_value: 0.0055 })} />);
  expect(screen.getByText('0,6%')).toBeTruthy();
});

it('FR-10: чистые проценты не регрессируют (0.75 → 75.0%)', () => {
  render(<MetricDetails metric={makeMetric({ id: 'CI_SUCCESS_RATE', raw_value: 0.75 })} />);
  expect(screen.getByText('75,0%')).toBeTruthy();
});

it('FR-10: CI run/attempt выводятся', () => {
  const base: Evidence = {
    id: 'e1',
    source: 'github',
    kind: 'run',
    description: 'CI run',
    path: null,
    revision: null,
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: null,
  };
  render(
    <MetricDetails
      metric={makeMetric({ raw_value: 1, evidence: [{ ...base, run_id: '12345', attempt: 2 }] })}
    />,
  );
  expect(screen.getByText('Запуск CI').nextElementSibling?.textContent).toBe('12345/2');
});

it('FR-10: dependency (ecosystem/package@version) выводится', () => {
  const base: Evidence = {
    id: 'e1',
    source: 'osv',
    kind: 'dependency',
    description: 'dep',
    path: null,
    revision: null,
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: null,
  };
  render(
    <MetricDetails
      metric={makeMetric({
        raw_value: 1,
        evidence: [
          {
            ...base,
            dependency: {
              ecosystem: 'npm',
              package: 'lodash',
              version: '4.17.21',
              manifest_path: 'package.json',
              version_source: 'lock',
              origins: [],
            },
          },
        ],
      })}
    />,
  );
  expect(screen.getByText(/npm\/lodash@4\.17\.21/)).toBeTruthy();
});

it('FR-10: vulnerability_id выводится', () => {
  const base: Evidence = {
    id: 'e1',
    source: 'osv',
    kind: 'vuln',
    description: 'CVE',
    path: null,
    revision: null,
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: null,
  };
  render(
    <MetricDetails
      metric={makeMetric({
        raw_value: 1,
        evidence: [{ ...base, vulnerability_id: 'CVE-2024-1234' }],
      })}
    />,
  );
  expect(screen.getByText('Уязвимость').nextElementSibling?.textContent).toBe('CVE-2024-1234');
});

it('FR-10: секрет не показывает run/dependency/vulnerability', () => {
  const base: Evidence = {
    id: 'e1',
    source: 'git',
    kind: 'secret',
    description: 'leak',
    path: 'src/index.ts',
    revision: 'abc123',
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: null,
  };
  render(
    <MetricDetails
      metric={makeMetric({
        raw_value: 1,
        evidence: [
          {
            ...base,
            secret_match_type: 'aws_key',
            run_id: '12345',
            dependency: {
              ecosystem: 'npm',
              package: 'lodash',
              version: '4.17.21',
              manifest_path: 'package.json',
              version_source: 'lock',
              origins: [],
            },
            vulnerability_id: 'CVE-2024-1234',
          },
        ],
      })}
    />,
  );
  expect(screen.queryByText('Запуск CI')).toBeNull();
  expect(screen.queryByText(/lodash/)).toBeNull();
  expect(screen.queryByText('Уязвимость')).toBeNull();
  expect(screen.getByText('aws_key')).toBeTruthy();
  expect(screen.getByText('src/index.ts')).toBeTruthy();
  expect(document.body.textContent?.split('src/index.ts')).toHaveLength(2);
  expect(screen.getByText('Ревизия').nextElementSibling?.textContent).toBe('abc123');
});

it('FR-10: пустой evidence при reason: null → «причина не указана»', () => {
  render(<MetricDetails metric={makeMetric({ raw_value: 1, evidence: [] })} />);
  expect(screen.getByText(/Основания недоступны \(причина не указана\)/)).toBeTruthy();
  expect(document.querySelector('details')).toBeNull();
});

it('FR-10: sources collapse independently and TEST_PRESENCE keeps its 10-path limit', () => {
  const base: Evidence = {
    id: 'e',
    source: 'git',
    kind: 'test',
    description: 'test file',
    path: null,
    revision: null,
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: null,
  };
  const many: Evidence[] = Array.from({ length: 15 }, (_, i) => ({
    ...base,
    id: `e${i}`,
    path: `tests/t${i}.test.ts`,
  }));
  render(
    <MetricDetails
      metric={makeMetric({
        id: 'TEST_PRESENCE',
        raw_value: true,
        evidence: many,
        evidence_total: 15,
        evidence_limited: false,
      })}
    />,
  );
  const summary = screen.getByText('Источники (10)');
  const sources = summary.closest('details');
  expect(sources?.open).toBe(false);
  fireEvent.click(summary);
  expect(sources?.open).toBe(true);
  expect(screen.getAllByRole('listitem')).toHaveLength(10);
  const sourceTerms = screen.getAllByText('Источник', { selector: 'dt' });
  expect(sourceTerms.map((term) => term.nextElementSibling?.textContent)).toEqual(
    Array(10).fill('git'),
  );
  expect(
    screen.getByText(/Показано 10 оснований. Список ограничен профилем. Всего: 15/),
  ).toBeTruthy();
  fireEvent.click(summary);
  expect(sources?.open).toBe(false);
});

it('FR-10: DOC_README показывает только название метрики', () => {
  render(<MetricDetails metric={makeMetric({ id: 'DOC_README', raw_value: true })} />);
  expect(screen.getByText('README')).toBeTruthy();
  expect(screen.queryByText('DOC_README')).toBeNull();
});

it('FR-10: TEST_PRESENCE показывает только название метрики', () => {
  render(<MetricDetails metric={makeMetric({ id: 'TEST_PRESENCE', raw_value: false })} />);
  expect(screen.getByText('Наличие тестов')).toBeTruthy();
  expect(screen.queryByText('TEST_PRESENCE')).toBeNull();
});

it('FR-10: DOC_SUPPORT_SHARE показывает только название метрики', () => {
  render(<MetricDetails metric={makeMetric({ id: 'DOC_SUPPORT_SHARE', raw_value: 0.5 })} />);
  expect(screen.getByText('Сопроводительные документы')).toBeTruthy();
  expect(screen.queryByText('DOC_SUPPORT_SHARE')).toBeNull();
});

it('FR-10: SEC_SAST, CI_PRESENT и CI_REQUIRED_CHECKS тоже подписаны', () => {
  const { rerender } = render(
    <MetricDetails metric={makeMetric({ id: 'SEC_SAST', raw_value: false })} />,
  );
  expect(screen.getByText('Статический анализ безопасности')).toBeTruthy();
  expect(screen.queryByText('SEC_SAST')).toBeNull();

  rerender(<MetricDetails metric={makeMetric({ id: 'CI_PRESENT', raw_value: true })} />);
  expect(screen.getByText('Наличие CI')).toBeTruthy();
  expect(screen.queryByText('CI_PRESENT')).toBeNull();

  rerender(<MetricDetails metric={makeMetric({ id: 'CI_REQUIRED_CHECKS', raw_value: false })} />);
  expect(screen.getByText('Обязательные проверки CI')).toBeTruthy();
  expect(screen.queryByText('CI_REQUIRED_CHECKS')).toBeNull();
});

it('показывает балл за защиту ветки, когда правила обязательных проверок недоступны', () => {
  render(
    <MetricDetails
      metric={makeMetric(
        {
          id: 'CI_REQUIRED_CHECKS',
          status: 'partial',
          raw_value: null,
          reason: {
            code: 'CI_BRANCH_PROTECTION_CONFIRMED',
            message: 'Защита ветки учитывается в оценке CI/CD.',
            cannot_conclude: 'GitHub не предоставил настройки обязательных проверок.',
          },
        },
        {
          description: 'Нужно ли пройти проверки CI перед слиянием в основную ветку.',
          normalized_score: 100,
          explanation: 'Балл начислен за защиту основной ветки.',
        },
      )}
    />,
  );
  expect(screen.getByText('Основная ветка защищена')).toBeTruthy();
  expect(screen.getByText('Балл за защиту ветки')).toBeTruthy();
  expect(screen.getByText('100,0')).toBeTruthy();
  expect(screen.getByText('Данные получены частично')).toBeTruthy();
  expect(screen.queryByText(/У RepoPulse нет прав на чтение настроек защиты ветки/)).toBeNull();
  expect(
    screen.getByText('Нужно ли пройти проверки CI перед слиянием в основную ветку.'),
  ).toBeTruthy();
  expect(screen.getByText('Защита ветки учитывается в оценке CI/CD.')).toBeTruthy();
  expect(screen.queryByText(/GitHub не предоставил настройки обязательных проверок/)).toBeNull();
  expect(screen.queryByText('N/A')).toBeNull();
});

it('FR-13: отсутствующий input.status → ошибка в блоке, без значения и N/A', () => {
  const metric = makeMetric({ raw_value: 12 });
  (metric.input as unknown as { status: unknown }).status = undefined;
  render(<MetricDetails metric={metric} />);
  expect(screen.getByRole('alert').textContent).toMatch(/отсутствует состояние полноты данных/i);
  expect(screen.queryByText('12,00')).toBeNull();
  expect(screen.queryByText('N/A')).toBeNull();
  expect(screen.queryByText('Не рассчитан')).toBeNull();
});

it('FR-13: неизвестное значение input.status → ошибка в блоке', () => {
  const metric = makeMetric({ raw_value: 12 });
  (metric.input as unknown as { status: unknown }).status = 'broken';
  render(<MetricDetails metric={metric} />);
  expect(screen.getByRole('alert').textContent).toMatch(/отсутствует состояние полноты данных/i);
  expect(screen.queryByText('12,00')).toBeNull();
});

it('FR-13: отсутствующий category.status → ошибка в карточке', () => {
  const category = makeCategory();
  (category as unknown as { status: unknown }).status = undefined;
  render(<CategoryCard category={category} />);
  expect(screen.getByRole('alert').textContent).toMatch(/отсутствует состояние полноты данных/i);
});

it('FR-13/FR-22: security keeps coverage and dependencies inside the relevant metric details', () => {
  const reason = {
    code: 'OSV_PARTIAL',
    message: 'Часть зависимостей не проверена',
    cannot_conclude: 'Отсутствие уязвимостей не подтверждено',
  };
  const secretEvidence: Evidence = {
    id: 'secret-evidence',
    source: 'git',
    kind: 'secret_match',
    description: 'DO_NOT_RENDER_SECRET_VALUE',
    path: 'config/app.yml',
    revision: 'abc123',
    url: null,
    run_id: null,
    attempt: null,
    dependency: null,
    vulnerability_id: null,
    secret_match_type: 'suspicious_assignment',
  };
  const secrets = makeMetric(
    {
      id: 'SEC_SECRETS',
      raw_value: 1,
      unit: 'secret_scan',
      status: 'partial',
      reason,
      evidence: [secretEvidence],
    },
    { normalized_score: null },
  );
  const osv = makeMetric(
    { id: 'SEC_VULN_RISK', raw_value: null, unit: 'risk', status: 'not_applicable', reason },
    { normalized_score: null },
  );
  const sast = makeMetric({ id: 'SEC_SAST', raw_value: false, unit: 'bool', status: 'complete' });
  const category = makeCategory({
    id: 'security',
    status: 'partial',
    reason: null,
    coverage: { ...makeCategory().coverage, total: 3, calculated: 1, percentage: 33.3 },
    metrics: [secrets, osv, sast],
  });
  const sample = {
    collected: 1,
    total: 2,
    numerator: null,
    denominator: null,
    excluded: null,
    excluded_reason: null,
  };
  const sources: SourceState[] = [
    {
      source: 'git',
      scope: 'secret_history',
      status: 'partial',
      reason,
      sample,
      obtained_at: null,
      fingerprint: null,
      metric_ids: ['SEC_SECRETS'],
    },
    ...(['npm', 'Maven', 'Go'] as const).map((ecosystem) => ({
      source: 'git' as const,
      scope: `dependencies_${ecosystem.toLowerCase()}`,
      status: 'complete' as const,
      reason: null,
      sample,
      obtained_at: null,
      fingerprint: null,
    })),
    {
      source: 'osv',
      scope: 'osv',
      status: 'partial',
      reason,
      sample,
      obtained_at: null,
      fingerprint: null,
      metric_ids: ['SEC_VULN_RISK'],
    },
  ];
  const dependencies: Dependency[] = [
    {
      ecosystem: 'npm',
      package: 'left-pad',
      version: '1.3.0',
      manifest_path: 'package.json',
      version_source: 'npm_lock_v3',
      origins: [
        { manifest_path: 'package-lock.json', version_source: 'npm_lock_v3' },
        { manifest_path: 'packages/web/package.json', version_source: 'npm_lock_v3' },
      ],
    },
    {
      ecosystem: 'Maven',
      package: 'org.example:sample',
      version: '1.2.3',
      manifest_path: 'pom.xml',
      version_source: 'maven_declaration',
      origins: [{ manifest_path: 'pom.xml', version_source: 'maven_declaration' }],
    },
    {
      ecosystem: 'Go',
      package: 'example.com/module',
      version: 'v1.2.3',
      manifest_path: 'go.mod',
      version_source: 'go_require_declaration',
      origins: [{ manifest_path: 'go.mod', version_source: 'go_require_declaration' }],
    },
  ];

  render(
    <CategoryCard
      category={category}
      reportDetails
      sources={sources}
      dependencies={dependencies}
    />,
  );

  const categoryDetails = screen.getByText('Показать основания').closest('details');
  expect(categoryDetails?.open).toBe(false);
  const risk = document.getElementById('metric-SEC_VULN_RISK')!;
  expect(categoryDetails?.contains(risk)).toBe(true);
  expect(within(risk).getByText('Запросы OSV')).toBeTruthy();
  expect(within(risk).getByText('Зависимости Maven')).toBeTruthy();
  expect(within(risk).getAllByText('OSV')).toHaveLength(2);
  expect(within(risk).getByText(/org.example:sample@1.2.3/)).toBeTruthy();
  expect(document.getElementById('metric-SEC_SAST')?.contains(risk)).toBe(false);
  fireEvent.click(screen.getByText('Показать основания'));
  expect(categoryDetails?.open).toBe(true);
  const sourceToggle = within(risk).getByText('Источники (0)', { selector: 'summary' });
  const sourceDetails = sourceToggle.closest('details');
  expect(sourceDetails?.open).toBe(false);
  fireEvent.click(sourceToggle);
  expect(sourceDetails?.open).toBe(true);
  const npmToggle = within(risk).getByLabelText('Зависимости npm (1)');
  const mavenToggle = within(risk).getByLabelText('Зависимости Maven (1)');
  expect(npmToggle.closest('details')?.open).toBe(false);
  expect(mavenToggle.closest('details')?.open).toBe(false);
  fireEvent.click(npmToggle);
  expect(npmToggle.closest('details')?.open).toBe(true);
  const packageName = within(risk).getByText('left-pad@1.3.0');
  expect(packageName.closest('summary')).toBeNull();
  expect(packageName.closest('details')).toBe(npmToggle.closest('details'));
  expect(packageName.parentElement?.querySelector('details')).toBeNull();
  const packageDetails = within(packageName.parentElement!);
  expect(packageDetails.getByText('package-lock.json').previousElementSibling?.textContent).toBe(
    'Манифест',
  );
  expect(mavenToggle.closest('details')?.open).toBe(false);
  const secretSource = screen.getByText('Поиск секретов в истории').closest('dl')!;
  expect(within(secretSource).getByText('Источник').nextElementSibling?.textContent).toBe('Git');
  expect(within(secretSource).getByText('Данные получены частично')).toBeTruthy();
  expect(screen.getByText(/Запросы OSV/)).toBeTruthy();
  expect(screen.getByText('Зависимости Maven')).toBeTruthy();
  expect(screen.getByText(/org.example:sample@1.2.3/)).toBeTruthy();
  expect(screen.getByText('package-lock.json')).toBeTruthy();
  expect(screen.getByText('packages/web/package.json')).toBeTruthy();
  expect(
    screen.getAllByText(/Версия объявлена в манифесте; фактический граф сборки не подтверждён/)
      .length,
  ).toBeGreaterThanOrEqual(2);
  expect(screen.getAllByText(/Отсутствие уязвимостей не подтверждено/).length).toBeGreaterThan(0);
  expect(screen.getByText('Строка, похожая на значение токена или пароля')).toBeTruthy();
  expect(screen.getByText('config/app.yml')).toBeTruthy();
  expect(screen.getByText('abc123')).toBeTruthy();
  expect(screen.queryByText('DO_NOT_RENDER_SECRET_VALUE')).toBeNull();
  expect(
    screen.getAllByText(/Наличие конфигурации не подтверждает успешный запуск SAST/).length,
  ).toBeGreaterThan(0);
  fireEvent.click(npmToggle);
  expect(npmToggle.closest('details')?.open).toBe(false);
  fireEvent.click(sourceToggle);
  expect(sourceDetails?.open).toBe(false);
  expect(categoryDetails?.open).toBe(true);
});

it('shows dimensionless risk without an internal unit label', () => {
  render(
    <MetricDetails metric={makeMetric({ id: 'SEC_VULN_RISK', raw_value: 15, unit: 'risk' })} />,
  );
  expect(screen.getByText('Риск')).toBeTruthy();
  expect(screen.getByText('15')).toBeTruthy();
  expect(screen.queryByText('risk', { exact: true })).toBeNull();
});

it('does not append secret_scan or claim no matches when the scan result is unknown', () => {
  render(
    <MetricDetails
      metric={makeMetric(
        {
          id: 'SEC_SECRETS',
          raw_value: null,
          unit: 'secret_scan',
          status: 'partial',
          evidence_total: null,
        },
        { normalized_score: null },
      )}
    />,
  );
  expect(screen.getByText('Результат сканирования')).toBeTruthy();
  expect(screen.getByText('Не определён')).toBeTruthy();
  expect(document.body.textContent).not.toContain('secret_scan');
  expect(screen.queryByText(/совпадений не обнаружено/i)).toBeNull();
});

it('FR-22: SEC_SECRETS never renders raw_value even if it contains unsafe text', () => {
  const metric = makeMetric(
    {
      id: 'SEC_SECRETS',
      raw_value: 'DO_NOT_RENDER_RAW_SECRET',
      unit: 'secret_scan',
      status: 'complete',
      evidence_total: 1,
      evidence: [
        {
          id: 'secret-evidence',
          source: 'git',
          kind: 'secret_match',
          description: 'DO_NOT_RENDER_EVIDENCE_SECRET',
          path: 'config/app.yml',
          revision: 'abc123',
          url: null,
          run_id: null,
          attempt: null,
          dependency: null,
          vulnerability_id: null,
          secret_match_type: 'private_key_header',
        },
      ],
    },
    { normalized_score: 50 },
  );

  render(<MetricDetails metric={metric} />);

  expect(screen.getByText('Обнаружены потенциальные совпадения')).toBeTruthy();
  expect(screen.getByText('Заголовок закрытого ключа')).toBeTruthy();
  expect(screen.getByText('config/app.yml')).toBeTruthy();
  expect(screen.getByText('abc123')).toBeTruthy();
  expect(screen.queryByText(/DO_NOT_RENDER_/)).toBeNull();
});
