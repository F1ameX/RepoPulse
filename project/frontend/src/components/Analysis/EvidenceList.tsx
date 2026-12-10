import type { Evidence, Reason } from '@/types';
import { isSafeUrl } from '@/lib/metricFormatting';
import { MetadataList } from './MetadataList';
import styles from './Analysis.module.css';

const SECRET_MATCH_LABELS: Record<string, string> = {
  private_key_header: 'Заголовок закрытого ключа',
  suspicious_assignment: 'Строка, похожая на значение токена или пароля',
};

export function EvidenceList({
  evidence,
  limited,
  total,
  reason,
  limit,
  secret = false,
  collapsible = false,
  showHeading = true,
}: {
  evidence: Evidence[];
  limited: boolean;
  total: number | null;
  reason: Reason | null;
  limit?: number;
  secret?: boolean;
  collapsible?: boolean;
  showHeading?: boolean;
}) {
  if (!evidence || evidence.length === 0) {
    return (
      <div className={styles.evidenceBlock}>
        {!collapsible && showHeading && <strong>Основания: </strong>}
        <span>
          Основания недоступны
          {reason ? ` (${reason.message})` : ' (причина не указана)'}
        </span>
      </div>
    );
  }

  const visible = limit !== undefined ? evidence.slice(0, limit) : evidence;
  const truncated = visible.length < evidence.length;
  const showHint = limited || truncated;

  const content = (
    <>
      <ul className={styles.evidenceList}>
        {visible.map((ev) => {
          const isSecret = secret || !!ev.secret_match_type;
          return (
            <li key={ev.id}>
              <div>
                {isSecret
                  ? (SECRET_MATCH_LABELS[ev.secret_match_type ?? ''] ??
                    (ev.secret_match_type || 'Тип совпадения не определён'))
                  : ev.description}
              </div>
              <MetadataList
                fields={[
                  ['Источник', isSecret ? null : ev.source],
                  ['Путь', ev.path],
                  ['Ревизия', ev.revision],
                  [
                    'Запуск CI',
                    !isSecret && ev.run_id
                      ? `${ev.run_id}${ev.attempt !== null ? `/${ev.attempt}` : ''}`
                      : null,
                  ],
                  [
                    'Зависимость',
                    !isSecret && ev.dependency
                      ? `${ev.dependency.ecosystem}/${ev.dependency.package}@${ev.dependency.version}`
                      : null,
                  ],
                  ['Уязвимость', isSecret ? null : ev.vulnerability_id],
                ]}
              />
              {isSecret ? null : isSafeUrl(ev.url) ? (
                <>
                  {' '}
                  <a href={ev.url} target="_blank" rel="noopener noreferrer">
                    [ссылка]
                  </a>
                </>
              ) : (
                <span className={styles.hint}>
                  Ссылка на источник недоступна
                  {ev.url && ` ${ev.url}`}
                </span>
              )}
            </li>
          );
        })}
      </ul>
      {showHint && (
        <p className={styles.hint}>
          Показано {visible.length}
          {truncated && ` из ${evidence.length}`} оснований
          {limited && '; список ограничен профилем'}.{total !== null && ` Всего: ${total}.`}
        </p>
      )}
    </>
  );

  return collapsible ? (
    <details className={styles.evidenceBlock} data-evidence>
      <summary className={styles.evidenceSummary}>Источники ({visible.length})</summary>
      {content}
    </details>
  ) : (
    <div className={styles.evidenceBlock}>
      {showHeading && <strong>Основания:</strong>}
      {content}
    </div>
  );
}
