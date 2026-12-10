import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Link, useLocation, useNavigationType } from 'react-router-dom';
import { Button, Message } from '@/components';
import { SkeletonRows } from '@/components/SkeletonRows';
import { useAuth } from '@/components/Auth/AuthContext';
import { GuestAction } from '@/components/Auth/GuestAction';
import { ButtonLink } from '@/components/Button/ButtonLink';
import { PageLayout } from '@/components/Page/PageLayout';
import pageStyles from '@/components/Page/Page.module.css';
import { formatUtc, isSessionError } from '@/lib/analysisView';
import { roundHalfUp } from '@/lib/metricFormatting';
import {
  clearHistoryView,
  readHistoryView,
  saveHistoryView,
  type HistoryView,
} from '@/lib/historyView';
import { ApiError } from '@/services/api';
import { repositoryService } from '@/services/repositoryService';
import styles from './HistoryPage.module.css';

function HistoryList({
  context,
  restore,
  onExpired,
  hidden,
}: {
  context: string;
  restore: boolean;
  onExpired: () => void;
  hidden: boolean;
}) {
  const [view, setView] = useState<HistoryView | null>(() =>
    restore ? readHistoryView(context) : null,
  );
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<'refresh' | 'page' | null>(null);
  const current = useRef(view);
  const request = useRef<AbortController | null>(null);
  const active = useRef(false);
  const restoredPosition = useRef(view?.scrollY ?? 0);
  const cursors = useRef(new Set<string>());

  const rememberPosition = useCallback(() => {
    if (!current.current || !readHistoryView(context)) return;
    current.current = { ...current.current, scrollY: window.scrollY };
    saveHistoryView(context, current.current);
  }, [context]);

  const load = useCallback(
    async (refresh = false) => {
      if (request.current) return;
      const controller = new AbortController();
      request.current = controller;
      const cursor = refresh ? undefined : (current.current?.nextCursor ?? undefined);
      setPending(true);
      setError(null);
      try {
        const page = await repositoryService.listReports(cursor, controller.signal);
        if (!active.current || controller.signal.aborted) return;
        if (
          page.next_cursor &&
          (page.next_cursor === cursor || (!refresh && cursors.current.has(page.next_cursor)))
        ) {
          throw new Error('Invalid history cursor');
        }
        if (refresh) cursors.current.clear();
        if (cursor) cursors.current.add(cursor);
        const previous = refresh ? [] : (current.current?.items ?? []);
        const ids = new Set(previous.map((item) => item.report_id));
        const next = {
          items: [...previous, ...page.items.filter((item) => !ids.has(item.report_id))],
          nextCursor: page.next_cursor,
          scrollY: refresh ? 0 : window.scrollY,
        };
        current.current = next;
        saveHistoryView(context, next);
        setView(next);
        if (refresh) window.scrollTo(0, 0);
      } catch (failure) {
        if (!active.current || controller.signal.aborted) return;
        if (
          failure instanceof ApiError &&
          (isSessionError(failure.code) || failure.code === 'FORBIDDEN')
        ) {
          clearHistoryView();
          current.current = null;
          onExpired();
        } else setError(refresh ? 'refresh' : 'page');
      } finally {
        if (request.current === controller) {
          request.current = null;
          if (active.current) setPending(false);
        }
      }
    },
    [context, onExpired],
  );

  useEffect(() => {
    active.current = true;
    if (!current.current) void load();
    window.addEventListener('scroll', rememberPosition, { passive: true });
    return () => {
      active.current = false;
      request.current?.abort();
      request.current = null;
      rememberPosition();
      window.removeEventListener('scroll', rememberPosition);
    };
  }, [load, rememberPosition]);

  useLayoutEffect(() => {
    if (restoredPosition.current > 0) window.scrollTo(0, restoredPosition.current);
  }, []);

  return (
    <div hidden={hidden} className={styles.list}>
      <div className={styles.actions}>
        <Button variant="secondary" disabled={pending} onClick={() => void load(true)}>
          Обновить историю
        </Button>
        <ButtonLink to="/" state={{ newAnalysis: true }}>
          Новый анализ
        </ButtonLink>
      </div>
      {view && view.items.length > 0 && (
        <table className={`${styles.table} stateEnter`} aria-label="Сохранённые отчёты">
          <thead>
            <tr>
              <th scope="col">Репозиторий</th>
              <th scope="col">Дата сохранения (UTC)</th>
              <th scope="col">Score</th>
              <th scope="col">Данные</th>
            </tr>
          </thead>
          <tbody>
            {view.items.map((report) => (
              <tr key={report.report_id}>
                <th scope="row">
                  {report.repository.owner}/{report.repository.name}
                  <Link
                    className={styles.reportLink}
                    to={`/report/${report.report_id}`}
                    onClick={rememberPosition}
                    aria-label={`Открыть отчёт: ${report.repository.owner}/${report.repository.name}`}
                  >
                    Открыть отчёт
                  </Link>
                </th>
                <td>{formatUtc(report.completed_at)}</td>
                <td className={styles.score}>
                  {report.overall_score === null
                    ? 'Оценка не рассчитана'
                    : roundHalfUp(report.overall_score, 1).replace('.', ',') + ' / 100'}
                </td>
                <td>{report.partial ? 'Частичные данные' : 'Без ограничений по данным'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {view && !view.items.length && <p className="stateEnter">У вас пока нет отчётов</p>}
      {pending && (
        <>
          <Message variant="info">Загружаем историю отчётов</Message>
          <SkeletonRows compact={!!view} />
        </>
      )}
      {error && (
        <Message
          variant="warning"
          actions={
            <Button variant="secondary" onClick={() => void load(error === 'refresh')}>
              Повторить
            </Button>
          }
        >
          Не удалось загрузить историю
        </Message>
      )}
      {view?.nextCursor && !error && (
        <Button variant="secondary" disabled={pending} onClick={() => void load()}>
          Показать ещё
        </Button>
      )}
    </div>
  );
}

function HistorySignIn({ expired }: { expired?: boolean }) {
  return (
    <Message
      variant="warning"
      actions={
        <>
          <ButtonLink to="/login" variant="secondary" state={{ expired }}>
            Войти
          </ButtonLink>
          <ButtonLink to="/register" variant="secondary">
            Зарегистрироваться
          </ButtonLink>
          {expired ? (
            <GuestAction />
          ) : (
            <ButtonLink to="/" state={{ newAnalysis: true }}>
              Новый анализ
            </ButtonLink>
          )}
        </>
      }
    >
      {expired ? 'Сессия истекла. Войдите снова' : 'Войдите, чтобы открыть историю отчётов'}
    </Message>
  );
}

export default function HistoryPage() {
  const location = useLocation();
  const navigationType = useNavigationType();
  const auth = useAuth();
  const context = JSON.stringify([auth?.account, auth?.revision]);
  const [denied, setDenied] = useState<string | null>(null);
  const onExpired = useCallback(() => setDenied(context), [context]);
  const expired = auth?.expired || denied === context;
  const login = !expired && auth?.account?.login;
  return (
    <PageLayout>
      <h1 className={pageStyles.title}>{login || 'История отчётов'}</h1>
      {login && <h2 className={styles.subtitle}>История отчётов</h2>}
      <div className={styles.content}>
        {auth?.checking && <Message variant="info">Проверяем сессию</Message>}
        {auth?.unavailable && !auth.checking && (
          <Message
            variant="warning"
            actions={
              <Button variant="secondary" onClick={auth.recheck}>
                Повторить
              </Button>
            }
          >
            Не удалось загрузить историю
          </Message>
        )}
        {auth?.account && !expired ? (
          <HistoryList
            key={`${context}/${location.key}`}
            context={context}
            restore={navigationType === 'POP' || location.state?.restoreHistory === true}
            onExpired={onExpired}
            hidden={auth.checking || !!auth.unavailable}
          />
        ) : (
          !auth?.checking && !auth?.unavailable && <HistorySignIn expired={expired} />
        )}
      </div>
    </PageLayout>
  );
}
