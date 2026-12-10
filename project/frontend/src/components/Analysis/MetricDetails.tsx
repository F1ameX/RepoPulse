import type { Dependency, Metric, SourceState, Vulnerability } from '@/types';
import { formatUtc } from '@/lib/analysisView';
import {
  formatActivityObservation,
  formatRawValue,
  formatSample,
  isKnownStatus,
  METRIC_LABELS,
  roundHalfUp,
  STATUS_LABELS,
} from '@/lib/metricFormatting';
import {
  formatReportExplanation,
  formatReportReason,
  formatReportSentence,
} from '@/lib/reportPresentation';
import { EvidenceList } from './EvidenceList';
import { MetadataList } from './MetadataList';
import { SecurityDetails } from './SecurityDetails';
import styles from './Analysis.module.css';

const EXCLUSION_LABELS: Record<string, string> = {
  cancelled: 'отменено',
  skipped: 'пропущено',
  neutral: 'без результата',
};

export function MetricDetails({
  metric,
  sha,
  label,
  anchor,
  sharedExplanationId,
  sources,
  dependencies,
  vulnerabilities,
}: {
  metric: Metric;
  sha?: string | null;
  label?: string;
  anchor?: string;
  sharedExplanationId?: string;
  sources?: SourceState[];
  dependencies?: Dependency[];
  vulnerabilities?: Vulnerability[];
}) {
  const { input } = metric;
  const sampleScore = metric.normalized_score === null ? (metric.sample_score ?? null) : null;
  const displayedScore = metric.normalized_score ?? sampleScore;
  const title = label ?? METRIC_LABELS[input.id] ?? 'Метрика отчёта';
  const unit =
    input.unit === 'commits_per_week'
      ? 'коммитов в неделю'
      : input.unit === 'days'
        ? 'дн.'
        : ['bool', 'ratio', 'secret_scan', 'risk'].includes(input.unit)
          ? ''
          : input.unit;

  if (!isKnownStatus(input.status)) {
    return (
      <div className={styles.metricRow}>
        <dt>{title}</dt>
        <dd className={styles.metricDetails}>
          <div className={styles.naReason} role="alert">
            Не удалось отобразить метрику: отсутствует состояние полноты данных.
          </div>
        </dd>
      </div>
    );
  }

  const isUnavailable =
    input.status === 'unavailable' ||
    input.status === 'not_applicable' ||
    (input.id !== 'SEC_SECRETS' && (input.raw_value === null || input.raw_value === undefined));

  const secretScanResult =
    input.status === 'unavailable' || input.status === 'not_applicable'
      ? 'N/A'
      : input.evidence.length > 0 ||
          (input.evidence_total !== null && input.evidence_total > 0) ||
          input.raw_value === true
        ? 'Обнаружены потенциальные совпадения'
        : (input.evidence_total === 0 || input.raw_value === false) && input.status === 'complete'
          ? 'Совпадений в проверенном охвате не обнаружено'
          : (input.evidence_total === 0 || input.raw_value === false) && input.status === 'partial'
            ? 'В проверенной части совпадений не обнаружено'
            : 'Не определён';

  const formattedRaw =
    input.id === 'SEC_SECRETS'
      ? secretScanResult
      : input.id === 'SEC_SAST' && !isUnavailable && typeof input.raw_value === 'boolean'
        ? input.raw_value
          ? 'Конфигурация найдена'
          : input.status === 'complete'
            ? 'Конфигурация не найдена'
            : 'В проверенной области конфигурация не обнаружена'
        : isUnavailable
          ? 'N/A'
          : formatRawValue(input.id, input.raw_value);
  const usesBranchProtection =
    input.id === 'CI_REQUIRED_CHECKS' &&
    input.reason?.code === 'CI_BRANCH_PROTECTION_CONFIRMED' &&
    metric.normalized_score !== null;
  const displayRaw = usesBranchProtection
    ? 'Основная ветка защищена'
    : formatActivityObservation(input, formattedRaw);
  const showUnit = !isUnavailable && !!unit && !displayRaw.endsWith('%');

  const reason = usesBranchProtection
    ? formatReportSentence(input.reason?.message)
    : formatReportReason(input.reason);

  const evidenceLimit = input.id === 'TEST_PRESENCE' ? 10 : undefined;
  const riskSources = input.id === 'SEC_VULN_RISK';
  const riskLevels = [
    ['critical', 'Критические'],
    ['high', 'Высокие'],
    ['medium', 'Средние'],
    ['low', 'Низкие'],
  ] as const;
  const riskCounts =
    riskSources &&
    ((input.status === 'complete' && input.raw_value === 0) || Array.isArray(vulnerabilities))
      ? riskLevels.map(([level, title]): [string, number] => [
          title,
          new Set(
            (vulnerabilities ?? [])
              .filter((item) => item?.severity === level)
              .map(({ vulnerability_id, ecosystem, package: name, version }) =>
                JSON.stringify([vulnerability_id, ecosystem, name, version]),
              ),
          ).size,
        ])
      : null;
  const sourceDetails = (
    <>
      {(sources || dependencies) && (
        <SecurityDetails metricId={input.id} sources={sources} dependencies={dependencies} />
      )}
      <EvidenceList
        evidence={input.evidence}
        limited={input.evidence_limited}
        total={input.evidence_total}
        reason={input.reason}
        limit={evidenceLimit}
        secret={input.id === 'SEC_SECRETS'}
        collapsible={!riskSources}
        showHeading={!riskSources}
      />
    </>
  );

  return (
    <div
      className={styles.metricRow}
      id={anchor}
      tabIndex={anchor ? -1 : undefined}
      aria-describedby={sharedExplanationId}
    >
      <dt>{title}</dt>
      <dd className={styles.metricDetails}>
        <div className={styles.metricValueLine}>
          <div>
            <span className={styles.metricCaption}>
              {input.id === 'SEC_VULN_RISK'
                ? 'Риск'
                : input.id === 'SEC_SAST'
                  ? 'Конфигурация SAST'
                  : input.id === 'SEC_SECRETS'
                    ? 'Результат сканирования'
                    : usesBranchProtection
                      ? 'Что подтверждено'
                      : 'Исходное значение'}
            </span>
            <span key={displayRaw} className={`${styles.metricValue} stateEnter`}>
              {displayRaw}
            </span>
            {showUnit && <span> {unit}</span>}
          </div>
          <div>
            <span className={styles.metricCaption}>
              {usesBranchProtection
                ? 'Балл за защиту ветки'
                : sampleScore === null
                  ? 'Балл'
                  : 'Балл по выборке'}
            </span>
            <span key={displayedScore} className={`${styles.metricValue} stateEnter`}>
              {displayedScore === null
                ? input.status === 'complete' &&
                  input.raw_value === null &&
                  input.sample.denominator === 0
                  ? 'Не рассчитан: нет объектов для расчёта'
                  : 'Не рассчитан'
                : roundHalfUp(displayedScore, 1).replace('.', ',')}
            </span>
          </div>
        </div>

        {input.id === 'SEC_SECRETS' && input.status !== 'complete' && (
          <div className={styles.hint} style={{ marginBottom: '8px' }}>
            Неполное сканирование истории не подтверждает отсутствие секретов в непроверенных
            ревизиях.
          </div>
        )}

        {input.id === 'SEC_SAST' && (
          <div className={styles.hint} style={{ marginBottom: '8px' }}>
            Наличие конфигурации не подтверждает успешный запуск SAST.
          </div>
        )}

        {input.id === 'SEC_VULN_RISK' &&
          input.raw_value === null &&
          input.evidence.some((item) => item.vulnerability_id) && (
            <div className={styles.hint}>
              Известные находки:{' '}
              {(
                [
                  ['critical', 'критические'],
                  ['high', 'высокие'],
                  ['medium', 'средние'],
                  ['low', 'низкие'],
                  ['None', 'без уровня опасности'],
                  [null, 'уровень неизвестен'],
                ] as const
              )
                .map(([level, label]) => {
                  const count = input.evidence.filter(
                    (item) =>
                      item.vulnerability_id && (item.vulnerability_severity ?? null) === level,
                  ).length;
                  return count > 0 ? label + ' — ' + count : null;
                })
                .filter(Boolean)
                .join(', ')}
              .
            </div>
          )}
        {input.id === 'SEC_VULN_RISK' && input.raw_value === null && (
          <div className={styles.hint} style={{ marginBottom: '8px' }}>
            Риск не рассчитан: недостаточно данных для оценки; неизвестная версия или уровень OSV не
            означают отсутствие уязвимости.
          </div>
        )}

        {riskCounts && (
          <div>
            <strong>Уникальные находки по уровню опасности</strong>
            <MetadataList fields={riskCounts} />
          </div>
        )}
        {metric.description && <div className={styles.hint}>{metric.description}</div>}
        {reason && <div className={styles.naReason}>{reason}</div>}
        {input.status !== 'complete' &&
          (!formatReportSentence(input.reason?.message) ||
            !formatReportSentence(input.reason?.cannot_conclude)) && (
            <div className={styles.naReason} role="alert">
              Не удалось загрузить причину ограничения
            </div>
          )}
        <div>
          <strong>Состояние:</strong> <span>{STATUS_LABELS[input.status]}</span>
        </div>
        <div>
          <strong>Окно:</strong>{' '}
          {input.window
            ? `[${formatUtc(input.window.from)}, ${formatUtc(input.window.until)})`
            : sha
              ? `По снимку ${sha}`
              : 'Не определено'}
        </div>
        {input.observed_at && (
          <div>
            <strong>
              {input.id === 'ACT_DAYS_SINCE_LAST'
                ? input.status === 'partial'
                  ? 'Самый свежий коммит в выборке:'
                  : 'Последний коммит:'
                : 'Дата наблюдения:'}
            </strong>{' '}
            {formatUtc(input.observed_at)}
          </div>
        )}
        {!usesBranchProtection && (
          <div>
            <strong>Выборка:</strong> {formatSample(input.sample, input.id, metric.rule_version)}
          </div>
        )}
        {input.exclusions.length > 0 && (
          <div>
            <strong>Исключения:</strong>{' '}
            {input.exclusions
              .map(({ reason, count }) => `${EXCLUSION_LABELS[reason] ?? reason}: ${count}`)
              .join(', ')}
          </div>
        )}
        {input.series && input.series.length > 0 && (
          <div>
            <strong>Число коммитов по неделям:</strong> <span>{input.series.join(', ')}</span>
          </div>
        )}
        {!usesBranchProtection && !sharedExplanationId && metric.explanation && (
          <div>{formatReportExplanation(metric.explanation)}</div>
        )}
        {riskSources && (sources || dependencies || input.evidence.length > 0) ? (
          <details className={styles.evidenceBlock} data-evidence>
            <summary className={styles.evidenceSummary}>
              Источники ({input.evidence.length})
            </summary>
            {sourceDetails}
          </details>
        ) : (
          sourceDetails
        )}
      </dd>
    </div>
  );
}
