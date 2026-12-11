import type { MouseEvent } from 'react';
import { Button, Message } from '@/components';
import { isKnownStatus, roundHalfUp, STATUS_LABELS } from '@/lib/metricFormatting';
import {
  formatReportSentence,
  formatSourceName,
  formatSourceScope,
  isReportCoverage,
} from '@/lib/reportPresentation';
import type { Coverage, DataStatus, MetricInput, Reason, Sample, SourceState } from '@/types';
import { MetadataList } from './MetadataList';
import styles from './Analysis.module.css';

type Target = { category: string; label: string; input: MetricInput };

function hasReason(reason: Reason | null | undefined): boolean {
  return (
    !!reason &&
    [reason.code, reason.message, reason.cannot_conclude].every(
      (value) => typeof value === 'string' && value.trim().length > 0,
    )
  );
}

function coverageText({ collected, total }: Sample): string {
  if (collected == null)
    return total == null
      ? 'Размер выборки неизвестен'
      : `Всего ${total}; полученный объём неизвестен`;
  if (total == null) return `Получено ${collected}. Полный объем неизвестен`;
  return `Получено ${collected} из ${total}${total > 0 ? ` (${roundHalfUp((collected / total) * 100, 1)}%)` : ''}`;
}

function LimitationDetails({
  status,
  reason,
  sample,
}: {
  status: DataStatus;
  reason: Reason | null;
  sample: Sample;
}) {
  const message = formatReportSentence(reason?.message);
  const cannotConclude = formatReportSentence(reason?.cannot_conclude);
  return (
    <>
      <div>{STATUS_LABELS[status]}</div>
      {message && <div>{message}</div>}
      <div>{coverageText(sample)}</div>
      {cannotConclude && <div>{cannotConclude}</div>}
    </>
  );
}

function sameLimitation(input: MetricInput, source: SourceState): boolean {
  return (
    source.status === input.status &&
    source.reason?.code === input.reason?.code &&
    source.reason?.message === input.reason?.message &&
    source.reason?.cannot_conclude === input.reason?.cannot_conclude &&
    source.sample.collected === input.sample.collected &&
    source.sample.total === input.sample.total
  );
}

function SourceLimitation({ source }: { source: SourceState }) {
  return (
    <>
      <MetadataList
        fields={[
          ['Источник', formatSourceName(source.source)],
          ['Область', formatSourceScope(source.scope)],
        ]}
      />
      <LimitationDetails {...source} />
    </>
  );
}

function MetricLink({ target }: { target: Target }) {
  const anchor = `metric-${target.input.id}`;
  const reveal = (event: MouseEvent<HTMLAnchorElement>) => {
    const metric = document.getElementById(anchor);
    const details = metric?.closest('details');
    if (!metric || !details) return;
    event.preventDefault();
    details.open = true;
    metric.focus({ preventScroll: true });
    metric.scrollIntoView?.({ block: 'start' });
  };
  return (
    <a className={styles.metadataLink} href={`#${anchor}`} onClick={reveal}>
      <span className={styles.metadataLabel}>{target.category}</span> <span>{target.label}</span>
    </a>
  );
}

export function ReportLimitations({
  targets,
  sources,
  coverage,
  incomplete,
  onReload,
}: {
  targets: Target[];
  sources: SourceState[] | undefined;
  coverage: Coverage | undefined;
  incomplete: boolean;
  onReload?: () => void;
}) {
  const limitedSources = (Array.isArray(sources) ? sources : []).filter(
    (source) =>
      source && source.sample && isKnownStatus(source.status) && source.status !== 'complete',
  );
  const metricEntries = targets
    .map((target) => ({
      target,
      sources: limitedSources.filter((source) => source.metric_ids?.includes(target.input.id)),
    }))
    .filter(
      ({ target, sources }) =>
        target.input.status !== 'complete' || target.input.reason || sources.length,
    );
  const unlinkedSources = limitedSources.filter(
    (source) => !targets.some(({ input }) => source.metric_ids?.includes(input.id)),
  );
  const invalidSources =
    !Array.isArray(sources) ||
    sources.some((source) => !source?.sample || !isKnownStatus(source.status));
  const missingReasons =
    targets.some(({ input }) => input.status !== 'complete' && !hasReason(input.reason)) ||
    limitedSources.some((source) => !hasReason(source.reason));
  const invalid = incomplete || invalidSources || missingReasons || !isReportCoverage(coverage, 12);
  const hasEntries = metricEntries.length > 0 || unlinkedSources.length > 0;

  return (
    <section
      id="report-limitations"
      tabIndex={-1}
      className={styles.categoryList}
      aria-label="Ограничения анализа"
    >
      <h2 className={styles.sectionTitle}>Ограничения анализа</h2>
      {isReportCoverage(coverage, 12) && (
        <MetadataList
          className={styles.metadataBlock}
          fields={[
            [STATUS_LABELS.partial, coverage.partial],
            [STATUS_LABELS.unavailable, coverage.unavailable],
            [STATUS_LABELS.not_applicable, coverage.not_applicable],
          ]}
        />
      )}
      {invalid && (
        <Message
          variant="error"
          actions={
            onReload && (
              <Button variant="secondary" onClick={onReload}>
                Повторить загрузку
              </Button>
            )
          }
        >
          Не удалось загрузить все сведения об ограничениях
        </Message>
      )}
      {!invalid && !hasEntries && <p>Ограничения по полученным данным не выявлены</p>}
      {hasEntries && (
        <ul className={styles.limitations}>
          {metricEntries.map(({ target, sources }) => (
            <li key={target.input.id}>
              <MetricLink target={target} />
              {(target.input.status !== 'complete' || target.input.reason) &&
                !sources.some((source) => sameLimitation(target.input, source)) && (
                  <LimitationDetails {...target.input} />
                )}
              {sources.map((source) => (
                <SourceLimitation key={`${source.source}/${source.scope}`} source={source} />
              ))}
            </li>
          ))}
          {unlinkedSources.map((source) => (
            <li key={`${source.source}/${source.scope}`}>
              <SourceLimitation source={source} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
