import { useNavigate } from 'react-router-dom';
import { Button, FeedbackMessage, Message } from '@/components';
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
  const { state, reload } = useReport(reportId);
  const submission = useAnalysisSubmission({
    onAccepted: (response) => {
      if (response.outcome === 'accepted') {
        navigate(`/analysis/${response.analysis_id}`);
        return;
      }

      if (
        response.outcome === 'reused' &&
        response.report_id === reportId
      ) {
        return;
      }

      if (
        response.outcome === 'reused' &&
        response.report_id !== reportId
      ) {
        navigate(`/analysis/${response.analysis_id}`);
      }
    },
  });
  if (state.kind === 'hidden')
    return (
      <>
        <FeedbackMessage view={reportFeedback(state, { onReload: () => void reload() })} />
        <ButtonLink to="/">Новый анализ</ButtonLink>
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
      <AnalysisTitle repository={report?.repository ?? repository} />
      {repositoryUrl && (
        <section className={styles.statusSection} aria-label="Повторный анализ">
          {submission.state.kind === 'idle' ? (
            <Button
              variant="secondary"
              disabled={submission.isPending}
              onClick={() => submission.retryNew(repositoryUrl)}
            >
              Проверить снова
            </Button>
          ) : submission.state.kind === 'submitting' ? (
            <Message variant="info">
              Отправляем новый запрос на анализ…
            </Message>
          ) : submission.state.kind === 'accepted' &&
          submission.state.outcome === 'reused' &&
          submission.state.reportId === reportId ? (
          <>
            <Message variant="info">
              Этот отчёт уже существует. Показан ранее сохранённый результат.
            </Message>

            <Button
              variant="secondary"
              disabled={submission.isPending}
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
      {!report && analysisId && (
        <p className={styles.notice}>
          Состояние анализа: <strong>Завершён</strong>
        </p>
      )}
      <FeedbackMessage
        className={styles.feedback}
        view={reportFeedback(state, { onReload: () => void reload() })}
      />
      {report && (
        <>
          <ReportHeader report={report} repositoryInTitle />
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
        </>
      )}
    </>
  );
}
