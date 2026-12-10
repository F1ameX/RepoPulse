import { useId, type MouseEvent, type ReactNode } from 'react';
import { Button, Message } from '@/components';
import { isSafeUrl } from '@/lib/metricFormatting';
import { formatReportExplanation } from '@/lib/reportPresentation';
import {
  CATEGORY_LABELS,
  COMPLEXITY_LABELS,
  findingsScope,
  PRIORITY_LABELS,
  SEVERITY_LABELS,
  sortFindings,
  sortRecommendations,
  validFindings,
  validRecommendations,
} from '@/lib/reportFindings';
import type { Finding, Report } from '@/types';
import { EvidenceList } from './EvidenceList';
import { MetadataList } from './MetadataList';
import styles from './Analysis.module.css';
import listStyles from './ReportFindings.module.css';

function ReportLink({ target, children }: { target: string; children: ReactNode }) {
  const follow = (event: MouseEvent<HTMLAnchorElement>) => {
    const element = document.getElementById(target);
    if (!element) return;
    event.preventDefault();
    const disclosures = [
      element.closest('details'),
      element.querySelector<HTMLDetailsElement>('details[data-evidence]'),
    ].filter((details): details is HTMLDetailsElement => details !== null && !details.open);
    for (const details of disclosures) {
      details.classList.add(styles.jumpOpen);
      details.open = true;
    }
    element.focus({ preventScroll: true });
    element.scrollIntoView?.({ block: 'start' });
    if (disclosures.length) {
      window.requestAnimationFrame(() => {
        for (const details of disclosures) details.classList.remove(styles.jumpOpen);
      });
    }
  };
  return (
    <a href={`#${target}`} onClick={follow}>
      {children}
    </a>
  );
}

const VULNERABILITY_SEVERITY_LABELS: Record<string, string> = {
  critical: 'Критический',
  high: 'Высокий',
  medium: 'Средний',
  low: 'Низкий',
};

function versionSourceLabel(source: string): string {
  const labels: Record<string, string> = {
    npm_lock_v2: 'npm lock v2',
    npm_lock_v3: 'npm lock v3',
    maven_declaration: 'Декларация Maven',
    maven_dependency_management: 'dependencyManagement Maven',
    go_require_declaration: 'Декларация require в go.mod',
  };
  return labels[source] ?? source;
}

function isDeclaredBuildVersion(source: string): boolean {
  return (
    source === 'maven_declaration' ||
    source === 'maven_dependency_management' ||
    source === 'go_require_declaration'
  );
}

function FindingEvidence({ finding, report }: { finding: Finding; report: Report }) {
  const categories = Array.isArray(report.categories) ? report.categories : [];
  const metrics = categories.flatMap((item) => (Array.isArray(item?.metrics) ? item.metrics : []));
  const category = categories.filter((item) => item?.id === finding.category);
  const matches = category.flatMap((item) =>
    Array.isArray(item.metrics)
      ? item.metrics.filter((metric) => metric?.input?.id === finding.rule_id)
      : [],
  );
  const metric = matches.length === 1 ? matches[0] : undefined;
  const available = metrics.flatMap((item) =>
    Array.isArray(item?.input?.evidence) ? item.input.evidence : [],
  );
  const ids = [...new Set(finding.evidence_ids)];
  const evidence = ids.flatMap((id) => {
    const matches = available.filter((item) => item?.id === id);
    const first = matches[0];
    return first && matches.every((item) => JSON.stringify(item) === JSON.stringify(first))
      ? [first]
      : [];
  });
  const safeEvidence =
    finding.rule_id === 'SEC_SECRETS'
      ? evidence.map((item) => ({
          ...item,
          secret_match_type: item.secret_match_type || 'Тип совпадения не определён',
        }))
      : evidence;
  const evidenceLimit = finding.rule_id === 'TEST_PRESENCE' ? 10 : safeEvidence.length;
  const visibleEvidenceCount = Math.min(safeEvidence.length, evidenceLimit);
  const showVulnerabilities =
    finding.rule_id === 'SEC_VULN_RISK' && finding.vulnerabilities.length > 0;
  const risk =
    metric &&
    !['unavailable', 'not_applicable'].includes(metric.input.status) &&
    metric.input.raw_value != null
      ? String(metric.input.raw_value)
      : 'Не рассчитан';
  const details = (
    <>
      <EvidenceList
        evidence={safeEvidence}
        limited={metric?.input.evidence_limited ?? false}
        total={metric?.input.evidence_total ?? null}
        reason={metric?.input.reason ?? null}
        limit={evidenceLimit}
        secret={finding.rule_id === 'SEC_SECRETS'}
        showHeading={false}
      />
      {showVulnerabilities && (
        <>
          <MetadataList fields={[['Риск', risk]]} className={styles.metadataBlock} />
          <ul className={styles.evidenceList}>
            {finding.vulnerabilities.map((item) => {
              const dependencies = Array.isArray(report.dependencies) ? report.dependencies : [];
              const dependency = dependencies.find(
                (candidate) =>
                  candidate.ecosystem === item.ecosystem &&
                  candidate.package === item.package &&
                  candidate.version === item.version,
              );
              const origins = dependency?.origins?.length
                ? dependency.origins
                : dependency
                  ? [
                      {
                        manifest_path: dependency.manifest_path,
                        version_source: dependency.version_source,
                      },
                    ]
                  : [];
              return (
                <li
                  key={`${item.vulnerability_id}/${item.ecosystem}/${item.package}/${item.version}`}
                >
                  <strong>{item.vulnerability_id}</strong>
                  <MetadataList
                    fields={[
                      ['Зависимость', `${item.ecosystem}/${item.package}@${item.version}`],
                      [
                        'Уровень',
                        item.severity
                          ? (VULNERABILITY_SEVERITY_LABELS[item.severity] ?? item.severity)
                          : 'Неизвестен',
                      ],
                    ]}
                  />
                  {origins.length === 0 && (
                    <div className={styles.hint}>
                      Сведения о манифесте и источнике версии недоступны.
                    </div>
                  )}
                  {origins.map((origin) => (
                    <div
                      className={styles.dependencyOrigin}
                      key={`${origin.manifest_path}/${origin.version_source}`}
                    >
                      <MetadataList
                        fields={[
                          ['Манифест', origin.manifest_path],
                          ['Источник версии', versionSourceLabel(origin.version_source)],
                        ]}
                      />
                      {isDeclaredBuildVersion(origin.version_source) && (
                        <div className={styles.hint}>
                          Версия объявлена в манифесте; фактический граф сборки не подтверждён.
                        </div>
                      )}
                    </div>
                  ))}
                  {isSafeUrl(item.evidence_url) && (
                    <a href={item.evidence_url} target="_blank" rel="noopener noreferrer">
                      Источник OSV
                    </a>
                  )}
                </li>
              );
            })}
          </ul>
        </>
      )}
    </>
  );

  return (
    <>
      {metric && <ReportLink target={`metric-${finding.rule_id}`}>Показать основание</ReportLink>}
      {(!metric || evidence.length !== ids.length) && (
        <p role="alert">Не удалось загрузить связанные основания</p>
      )}
      {safeEvidence.length > 0 || showVulnerabilities ? (
        <details className={styles.evidenceBlock} data-evidence>
          <summary className={styles.evidenceSummary}>Источники ({visibleEvidenceCount})</summary>
          {details}
        </details>
      ) : (
        details
      )}
    </>
  );
}

export function ReportFindings({
  report,
  onReload,
  explanationMode,
}: {
  report: Report;
  onReload?: () => void;
  explanationMode?: ReactNode;
}) {
  const prefix = useId();
  const savedFindings = report.findings;
  const savedRecommendations = report.recommendations;
  const findingsValid = validFindings(savedFindings);
  const recommendationsValid =
    validRecommendations(savedRecommendations) &&
    (!findingsValid || savedFindings.length > 0 || savedRecommendations.length === 0);
  const findings = findingsValid ? sortFindings(savedFindings) : [];
  const recommendations = recommendationsValid ? sortRecommendations(savedRecommendations) : [];
  const scope = findingsScope(report);
  const findingAnchor = (id: string) => `${prefix}-finding-${encodeURIComponent(id)}`;
  const recommendationAnchor = (id: string) => `${prefix}-recommendation-${encodeURIComponent(id)}`;
  const incomplete =
    ['partial', 'unavailable'].includes(scope) ||
    (Array.isArray(report.sources) &&
      report.sources.some(
        (source) => source?.status === 'partial' || source?.status === 'unavailable',
      ));
  const limitations = (
    <p className={styles.hint}>
      Часть проверок недоступна.{' '}
      <ReportLink target="report-limitations">Ограничения анализа</ReportLink>
    </p>
  );
  const error = (name: string) => (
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
      Не удалось загрузить {name}
    </Message>
  );
  const empty = (kind: 'findings' | 'recommendations') => {
    if (kind === 'recommendations') return <p>Для этого отчёта рекомендации не сформированы</p>;
    if (scope === 'error') return error('список проблем');
    if (scope === 'not_applicable') return <p>Применимые проверки отсутствуют</p>;
    if (scope === 'unavailable') return <p>Недостаточно данных для выявления проблем</p>;
    return <p>По выполненным проверкам проблемы не обнаружены</p>;
  };

  return (
    <>
      <section id="report-findings" className={styles.categoryList} aria-label="Проблемы">
        <h2 className={styles.sectionTitle}>Проблемы</h2>
        {findings.length > 0 && scope === 'error' && error('сведения о полноте списка')}
        {findingsValid && incomplete && limitations}
        {!findingsValid ? (
          error('список проблем')
        ) : !findings.length ? (
          empty('findings')
        ) : (
          <ul className={listStyles.list}>
            {findings.map((finding) => (
              <li key={finding.id} id={findingAnchor(finding.id)} tabIndex={-1}>
                <h3>
                  {finding.rule_id === 'SEC_SECRETS' ? 'Потенциальный секрет' : finding.title}
                </h3>
                <MetadataList
                  fields={[
                    ['Категория', CATEGORY_LABELS[finding.category]],
                    ['Критичность', SEVERITY_LABELS[finding.severity]],
                  ]}
                />
                {finding.rule_id === 'SEC_SECRETS' && (
                  <p>Действительность найденных данных не проверялась</p>
                )}
                <>
                  <p>{formatReportExplanation(finding.description)}</p>
                  <MetadataList
                    className={styles.metadataProse}
                    fields={[['Возможное последствие', finding.possible_consequence]]}
                  />
                  {finding.rule_id === 'SEC_SECRETS' && (
                    <p className={styles.hint}>Значение и исходная строка не отображаются.</p>
                  )}
                </>
                <FindingEvidence finding={finding} report={report} />
                <div className={listStyles.links}>
                  {recommendations
                    .filter((item) => item.finding_id === finding.id)
                    .map((item) => (
                      <ReportLink key={item.id} target={recommendationAnchor(item.id)}>
                        К рекомендации
                      </ReportLink>
                    ))}
                  {(!recommendationsValid ||
                    !recommendations.some((item) => item.finding_id === finding.id)) && (
                    <span>Связанная рекомендация недоступна</span>
                  )}
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      <section
        id="report-recommendations"
        className={styles.categoryList}
        aria-label="Рекомендации"
      >
        <h2 className={styles.sectionTitle}>Рекомендации</h2>
        {recommendations.length > 0 && explanationMode}
        {recommendationsValid && incomplete && limitations}
        {!recommendationsValid ? (
          error('рекомендации')
        ) : !recommendations.length ? (
          empty('recommendations')
        ) : (
          <ul className={listStyles.list}>
            {recommendations.map((recommendation) => {
              const finding = findings.find((item) => item.id === recommendation.finding_id);
              return (
                <li
                  key={recommendation.id}
                  id={recommendationAnchor(recommendation.id)}
                  tabIndex={-1}
                >
                  <h3>{recommendation.title}</h3>
                  <MetadataList
                    fields={[
                      ['Приоритет', PRIORITY_LABELS[recommendation.priority]],
                      ['Сложность', COMPLEXITY_LABELS[recommendation.complexity]],
                    ]}
                  />
                  <MetadataList
                    className={styles.metadataProse}
                    fields={[
                      ['Действие', recommendation.action],
                      ['Ожидаемая польза', recommendation.expected_benefit],
                    ]}
                  />
                  <p>{recommendation.explanation}</p>
                  {finding ? (
                    <ReportLink target={findingAnchor(finding.id)}>Показать основание</ReportLink>
                  ) : (
                    <p role="alert">Основание рекомендации недоступно</p>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </>
  );
}
