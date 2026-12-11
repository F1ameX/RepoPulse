import { useEffect, useState, type MouseEvent, type ReactNode } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useAuth } from '@/components/Auth/AuthContext';
import { reportReturnTo } from '@/lib/authNavigation';
import { Button, FeedbackMessage, Message } from '@/components';
import { SkeletonRows } from '@/components/SkeletonRows';
import { ButtonLink } from '@/components/Button/ButtonLink';
import { reportFeedback, submissionFeedback } from '@/components/FeedbackMessage/mappers';
import { useAnalysisSubmission } from '@/hooks/useAnalysisSubmission';
import { useReport } from '@/hooks/useReport';
import type { Repository } from '@/types';
import { CategoryList } from './CategoryList';
import { AnalysisTitle } from './AnalysisTitle';
import { ReportHeader } from './ReportHeader';
import { ReportFindings } from './ReportFindings';
import { ReportScore } from './ReportScore';
import { RecommendationExplanation } from './RecommendationExplanation';
import styles from './Analysis.module.css';

type ReportPosition = {
  link: HTMLAnchorElement;
  viewportTop: number;
  scrollY: number;
};

function returnDistance(position: ReportPosition): number {
  return position.link.isConnected
    ? position.link.getBoundingClientRect().top - position.viewportTop
    : position.scrollY - window.scrollY;
}

function ReportNavigation({ children }: { children: ReactNode }) {
  const [showBackToTop, setShowBackToTop] = useState(false);
  const [positions, setPositions] = useState<ReportPosition[]>([]);
  const previous = positions.at(-1);
  const [returnDirection, setReturnDirection] = useState<'up' | 'down' | null>(null);

  useEffect(() => {
    function updateVisibility() {
      setShowBackToTop(window.scrollY >= window.innerHeight * 0.65);
      const distance = previous ? returnDistance(previous) : 0;
      setReturnDirection(distance > 8 ? 'down' : distance < -8 ? 'up' : null);
    }

    const frame = window.requestAnimationFrame(updateVisibility);
    window.addEventListener('scroll', updateVisibility, { passive: true });
    window.addEventListener('resize', updateVisibility);
    return () => {
      window.cancelAnimationFrame(frame);
      window.removeEventListener('scroll', updateVisibility);
      window.removeEventListener('resize', updateVisibility);
    };
  }, [previous]);

  function rememberPosition(event: MouseEvent<HTMLDivElement>) {
    if (
      event.button !== 0 ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey ||
      !(event.target instanceof Element)
    ) {
      return;
    }

    const link = event.target.closest<HTMLAnchorElement>('a[href^="#"]');
    const fragment = link?.getAttribute('href')?.slice(1);
    if (!link || link.target || !fragment || !document.getElementById(fragment)) return;

    const position = {
      link,
      viewportTop: link.getBoundingClientRect().top,
      scrollY: window.scrollY,
    };
    setPositions((current) => [...current, position]);
  }

  function backToPreviousPosition() {
    if (!previous) return;
    const top = window.scrollY + returnDistance(previous);
    previous.link.focus({ preventScroll: true });
    window.scrollTo({ top });
    setPositions((current) => current.slice(0, -1));
  }

  function backToTop() {
    document.getElementById('report-top')?.focus({ preventScroll: true });
    window.scrollTo({ top: 0 });
  }

  return (
    <div className={styles.reportView} onClickCapture={rememberPosition}>
      <nav className={styles.sectionNav} aria-label="Разделы отчёта">
        <a href="#report-score">Оценка</a>
        <a href="#report-categories">Категории</a>
        <a href="#report-limitations">Ограничения</a>
        <a href="#report-findings">Проблемы</a>
        <a href="#report-recommendations">Рекомендации</a>
      </nav>
      {previous && returnDirection && (
        <Button
          className={styles.backToPrevious}
          variant="secondary"
          size="sm"
          aria-label="Вернуться к предыдущему месту"
          title="Вернуться к предыдущему месту"
          onClick={backToPreviousPosition}
        >
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <path
              d={returnDirection === 'down' ? 'M12 5v14m-6-6 6 6 6-6' : 'M12 19V5m-6 6 6-6 6 6'}
              stroke="currentColor"
              strokeWidth="1.75"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        </Button>
      )}
      {showBackToTop && (
        <Button
          className={styles.backToTop}
          variant="secondary"
          size="sm"
          aria-label="К началу отчёта"
          title="К началу отчёта"
          onClick={backToTop}
        >
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <path
              d="M5 4h14M12 20V8m-5 5 5-5 5 5"
              stroke="currentColor"
              strokeWidth="1.75"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        </Button>
      )}
      {children}
    </div>
  );
}

export function AnalysisResult({
  reportId,
  analysisId,
  repository,
}: {
  reportId: string;
  analysisId?: string;
  repository?: Repository;
}) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const auth = useAuth();
  const { state, reload } = useReport(reportId);
  const submission = useAnalysisSubmission({
    scope: pathname,
    requireAccount: !!auth?.account,
    onAccepted: (response, movedTo) => {
      if (response.outcome === 'accepted') {
        navigate(`/analysis/${response.analysis_id}`, { state: { movedTo } });
        return;
      }

      if (response.outcome === 'reused' && response.report_id === reportId) {
        return;
      }

      if (response.outcome === 'reused' && response.report_id !== reportId) {
        navigate(`/analysis/${response.analysis_id}`, { state: { movedTo, reused: true } });
      }
    },
  });
  if (state.kind === 'hidden')
    return (
      <>
        {!auth?.account && !analysisId && state.code === 'REPORT_NOT_FOUND' ? (
          <Message variant="warning">Войдите, чтобы открыть отчёт</Message>
        ) : (
          <FeedbackMessage view={reportFeedback(state, { onReload: () => void reload() })} />
        )}
        {(!auth?.account ||
          ['SESSION_REQUIRED', 'SESSION_EXPIRED', 'LOGIN_REQUIRED'].includes(state.code)) && (
          <ButtonLink
            to="/login"
            variant="secondary"
            state={{ returnTo: reportReturnTo(pathname) }}
          >
            Войти
          </ButtonLink>
        )}
        {auth?.account && (
          <ButtonLink to="/history" variant="secondary">
            В историю
          </ButtonLink>
        )}
      </>
    );
  const report = 'data' in state ? state.data : null;
  const mismatch = report !== null && analysisId !== undefined && report.analysis_id !== analysisId;
  if (mismatch)
    return (
      <Message
        variant="warning"
        actions={
          <Button variant="secondary" onClick={() => void reload()}>
            Повторить загрузку
          </Button>
        }
      >
        Не удалось загрузить отчёт
      </Message>
    );

  const currentRepository = report?.repository ?? repository;
  const repositoryUrl = currentRepository?.canonical_url;
  const moved = submission.validated?.moved_from && submission.validated.repository;
  const refreshActions = repositoryUrl
    ? submissionFeedback(submission.state, repositoryUrl, {
        retrySame: submission.retrySame,
        retryNew: () => submission.retryNew(repositoryUrl),
        onChangeUrl: () =>
          navigate('/', {
            state: { repositoryUrl },
          }),
        onOpen: (id) => navigate(`/analysis/${id}`),
      })
    : null;

  return (
    <>
      <header id="report-top" className={styles.reportHeading} tabIndex={-1}>
        <AnalysisTitle repository={report?.repository ?? repository} />
        <div className={styles.reportToolbar}>
          {(report || (auth?.account && (state.kind === 'error' || state.kind === 'offline'))) && (
            <div className={styles.statusActions}>
              {auth?.account && (
                <ButtonLink to="/history" variant="secondary" state={{ restoreHistory: true }}>
                  В историю
                </ButtonLink>
              )}
              {report && (
                <ButtonLink to="/" variant="secondary" state={{ newAnalysis: true }}>
                  Новый анализ
                </ButtonLink>
              )}
            </div>
          )}
          {repositoryUrl && (
            <section className={styles.statusSection} aria-label="Повторный анализ">
              {moved && (
                <Message variant="info">
                  Репозиторий перемещен: {moved.owner}/{moved.name}
                </Message>
              )}
              {submission.restoreError ? (
                <Message
                  variant="warning"
                  actions={
                    <Button variant="secondary" onClick={submission.retryRestore}>
                      Повторить восстановление
                    </Button>
                  }
                >
                  Не удалось восстановить отправку анализа
                </Message>
              ) : submission.state.kind === 'idle' ? (
                <Button
                  variant="secondary"
                  disabled={submission.isPending || submission.isRestoring}
                  onClick={() => submission.retryNew(repositoryUrl)}
                >
                  Проверить снова
                </Button>
              ) : submission.state.kind === 'submitting' ? (
                <Message variant="info">
                  {submission.isChecking
                    ? 'Проверяем доступность репозитория'
                    : 'Отправляем запрос на анализ…'}
                </Message>
              ) : submission.state.kind === 'accepted' &&
                submission.state.outcome === 'reused' &&
                submission.state.reportId === reportId ? (
                <>
                  <Message variant="info">Показан ранее сформированный актуальный отчет</Message>

                  <Button
                    variant="secondary"
                    disabled={submission.isPending || submission.isRestoring}
                    onClick={() => submission.retryNew(repositoryUrl)}
                  >
                    Проверить снова
                  </Button>
                </>
              ) : (
                <FeedbackMessage view={refreshActions} />
              )}
            </section>
          )}
        </div>
      </header>
      {!report && analysisId && (
        <p className={styles.notice}>
          Состояние анализа: <strong>Завершён</strong>
        </p>
      )}
      <FeedbackMessage
        className={styles.feedback}
        view={reportFeedback(state, { onReload: () => void reload() })}
      />
      {state.kind === 'loading' && !report && <SkeletonRows />}
      {report && (
        <ReportNavigation key={reportId}>
          <div className={styles.reportLayout}>
            <div className={styles.reportContent}>
              <ReportScore report={report} onReload={reload} />
              <CategoryList report={report} onReload={reload} />
              <ReportFindings
                report={report}
                onReload={reload}
                explanationMode={
                  Array.isArray(report.recommendations) && report.recommendations.length > 0 ? (
                    <RecommendationExplanation explanation={report.explanation} />
                  ) : null
                }
              />
            </div>
            <aside className={styles.reportMetadata} aria-label="Контекст сохранённого отчёта">
              <h2 className={styles.metadataTitle}>Снимок репозитория</h2>
              <ReportHeader report={report} repositoryInTitle />
            </aside>
          </div>
        </ReportNavigation>
      )}
    </>
  );
}
