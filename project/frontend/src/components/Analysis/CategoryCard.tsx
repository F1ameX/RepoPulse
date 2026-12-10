import { useId } from 'react';
import type { Category, CategoryId, Dependency, SourceState, Vulnerability } from '@/types';
import { formatCoverage, isKnownStatus, roundHalfUp, STATUS_LABELS } from '@/lib/metricFormatting';
import { formatReportReason } from '@/lib/reportPresentation';
import { MetricDetails } from './MetricDetails';
import { ScoreMeter } from './ScoreMeter';
import styles from './Analysis.module.css';

const CATEGORY_LABELS: Partial<Record<CategoryId, string>> = {
  activity: 'Активность',
  documentation: 'Документация',
  testing: 'Тестирование',
  security: 'Безопасность',
  ci_cd: 'CI/CD',
};

function emptyScoreLabel(category: Category): string {
  if (
    category.metrics.length > 0 &&
    category.metrics.every((metric) => metric.input.status === 'not_applicable')
  ) {
    return 'Неприменимо';
  }
  return 'Нет данных';
}

export function CategoryCard({
  category,
  sha,
  title,
  defaultOpen = false,
  reportDetails = false,
  sources,
  dependencies,
  vulnerabilities,
}: {
  category: Category;
  sha?: string | null;
  title?: string;
  defaultOpen?: boolean;
  reportDetails?: boolean;
  sources?: SourceState[];
  dependencies?: Dependency[];
  vulnerabilities?: Vulnerability[];
}) {
  const label = title ?? CATEGORY_LABELS[category.id] ?? category.id;
  const explanationId = useId();
  const explanation = category.explanation?.trim();

  if (!isKnownStatus(category.status)) {
    return (
      <section className={styles.categoryCard} aria-label={`Категория: ${label}`}>
        <header className={styles.categoryHeader}>
          <h3 className={styles.categoryTitle}>{label}</h3>
        </header>
        <p className={styles.naReason} role="alert">
          Не удалось отобразить категорию: отсутствует состояние полноты данных.
        </p>
      </section>
    );
  }

  const hasScore = category.score !== null;
  const scoreText = hasScore
    ? roundHalfUp(category.score!, 1).replace('.', ',')
    : emptyScoreLabel(category);

  return (
    <section className={styles.categoryCard} aria-label={`Категория: ${label}`}>
      <header className={styles.categoryHeader}>
        <h3 className={styles.categoryTitle}>{label}</h3>
        <div className={styles.categoryScore}>
          <span className={styles.metricCaption}>Балл</span>
          <span key={scoreText} className={`${styles.metricValue} stateEnter`}>
            {scoreText}
          </span>
          {hasScore && (
            <ScoreMeter
              className={styles.categoryMeter}
              value={category.score!}
              label={`Балл категории ${label}`}
            />
          )}
        </div>
      </header>

      <div className={styles.categoryMeta}>
        <div>
          <strong>Состояние:</strong>{' '}
          <span>
            {hasScore && category.coverage.calculated < category.coverage.total
              ? 'Частичные данные'
              : STATUS_LABELS[category.status]}
          </span>
        </div>
        <div>
          {reportDetails ? (
            `Рассчитано ${category.coverage.calculated} из ${category.coverage.total} метрик`
          ) : (
            <>
              <strong>Покрытие:</strong> {formatCoverage(category.coverage)}
            </>
          )}
        </div>
      </div>

      {category.reason && (
        <p className={styles.naReason} role="status">
          {formatReportReason(category.reason)}
        </p>
      )}

      {reportDetails && category.id === 'testing' && (
        <p className={styles.hint}>
          Проверяются признаки наличия тестов. Тесты не запускаются. Покрытие и успешность тестов не
          измеряются.
        </p>
      )}

      {category.explanation && (
        <p id={explanationId} className={styles.hint}>
          {category.explanation}
        </p>
      )}
      {reportDetails &&
        !hasScore &&
        !category.reason &&
        !category.metrics.some((metric) => metric.input.reason) && (
          <p className={styles.naReason}>Причина недоступности не определена</p>
        )}

      {category.metrics.length > 0 ? (
        <details className={styles.categoryDetails} open={defaultOpen}>
          <summary className={styles.categorySummary}>
            {reportDetails ? 'Показать основания' : `Показатели (${category.metrics.length})`}
          </summary>
          <dl className={styles.fields}>
            {category.metrics.map((metric) => (
              <MetricDetails
                key={metric.input.id}
                metric={metric}
                sources={reportDetails && category.id === 'security' ? (sources ?? []) : undefined}
                dependencies={
                  reportDetails && category.id === 'security' ? (dependencies ?? []) : undefined
                }
                vulnerabilities={metric.input.id === 'SEC_VULN_RISK' ? vulnerabilities : undefined}
                sha={sha}
                anchor={reportDetails ? `metric-${metric.input.id}` : undefined}
                sharedExplanationId={
                  metric.input.id === 'TEST_PRESENCE' &&
                  explanation &&
                  explanation === metric.explanation?.trim()
                    ? explanationId
                    : undefined
                }
              />
            ))}
          </dl>
        </details>
      ) : (
        <p className={styles.hint}>Показатели отсутствуют</p>
      )}
    </section>
  );
}
