import { useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { FeedbackMessage, Button, Input, Message } from '@/components';
import { submissionFeedback } from '@/components/FeedbackMessage/mappers';
import { isRepositoryCheckError, useAnalysisSubmission } from '@/hooks/useAnalysisSubmission';
import { PageLayout } from '@/components/Page/PageLayout';
import { GuestAction } from '@/components/Auth/GuestAction';
import { useAuth } from '@/components/Auth/AuthContext';
import { ButtonLink } from '@/components/Button/ButtonLink';
import { isSessionError } from '@/lib/analysisView';
import { URL_MESSAGES, validateRepositoryUrl } from '@/lib/repositoryUrl';
import { cn } from '@/lib/utils';
import pageStyles from '@/components/Page/Page.module.css';
import styles from './RepositoryInputPage.module.css';

function RepositoryForm() {
  const navigate = useNavigate();
  const location = useLocation();
  const auth = useAuth();
  const inputRef = useRef<HTMLInputElement>(null);
  const initialUrl =
    typeof location.state?.repositoryUrl === 'string' ? location.state.repositoryUrl : '';
  const [input, setInput] = useState<string | null>(initialUrl || null);
  const [localError, setLocalError] = useState('');
  const [focusRequest, setFocusRequest] = useState(0);
  const submission = useAnalysisSubmission({
    scope: location.state?.newAnalysis || initialUrl ? `/new/${location.key}` : '/',
    allowGuestCreation: true,
    minValidationNoticeMs: 800,
    requireAccount: !!auth?.account || !!auth?.expired,
    onAccepted: (response, movedTo) =>
      navigate(`/analysis/${response.analysis_id}`, {
        state: { movedTo, reused: response.outcome === 'reused' },
      }),
  });
  const url = input ?? submission.originalUrl ?? '';
  const error = submission.state.kind === 'confirmed-error' ? submission.state : null;
  const confirmation =
    url === submission.originalUrl && !(error && isRepositoryCheckError(error.code))
      ? submission.validated
      : null;
  const displayUrl = confirmation?.repository.canonical_url ?? url;
  const isPending = submission.isPending || submission.isRestoring;
  const blocked = isPending || submission.restoreError;
  const fieldError =
    localError || (error && Object.hasOwn(URL_MESSAGES, error.code) ? error.message : '');
  const sessionError = error && (isSessionError(error.code) || error.code === 'COOKIE_REQUIRED');
  const moved = confirmation?.moved_from && confirmation.repository;

  useEffect(() => {
    if (initialUrl || fieldError || focusRequest) inputRef.current?.focus();
  }, [initialUrl, fieldError, focusRequest]);

  const setUrl = (value: string) => {
    setInput(value);
    setLocalError('');
    if (!submission.hasUnconfirmed) submission.reset();
  };
  const submit = () => {
    if (blocked) return;
    if (submission.hasUnconfirmed && url === submission.originalUrl) {
      submission.retrySame();
      return;
    }
    const checked = validateRepositoryUrl(url);
    if (!checked.ok) {
      setLocalError(checked.message);
      inputRef.current?.focus();
      return;
    }
    if (
      submission.hasUnconfirmed &&
      !window.confirm('Прежний запрос мог быть принят. Отправить новый анализ с другим URL?')
    )
      return;
    submission.retryNew(url);
  };
  const changeUrl = () => {
    setInput(submission.originalUrl ?? url);
    setLocalError('');
    if (!submission.hasUnconfirmed) submission.reset();
    setFocusRequest((attempt) => attempt + 1);
  };
  const launchFeedback =
    !fieldError && !sessionError
      ? submissionFeedback(submission.state, url, {
          retrySame: submission.retrySame,
          retryNew: () => submission.retryNew(submission.originalUrl ?? url),
          onChangeUrl: changeUrl,
          onOpen: (id) => navigate(`/analysis/${id}`),
        })
      : null;

  return (
    <section className={styles.hero} aria-labelledby="project-title">
      <h1 id="project-title" className={cn(pageStyles.title, pageStyles.heroTitle)}>
        Техническое здоровье GitHub-репозитория
      </h1>
      <p className={styles.description}>
        RepoPulse анализирует историю, документацию, тесты, зависимости и CI/CD и выдаёт Repo Health
        Score от 0 до 100 с объяснением и рекомендациями.
      </p>
      <form
        className={styles.form}
        onSubmit={(event) => {
          event.preventDefault();
          submit();
        }}
        noValidate
        aria-busy={isPending}
      >
        <label className={styles.label} htmlFor="repository-url">
          URL репозитория
        </label>
        <div className={styles.controls}>
          <Input
            id="repository-url"
            ref={inputRef}
            className={styles.input}
            aria-invalid={!!fieldError}
            aria-describedby={fieldError ? 'repository-hint repository-error' : 'repository-hint'}
            type="text"
            inputMode="url"
            autoCapitalize="none"
            spellCheck={false}
            placeholder="https://github.com/username/repo"
            value={displayUrl}
            onChange={(event) => setUrl(event.target.value)}
            onPaste={(event) => {
              event.preventDefault();
              const input = event.currentTarget;
              setUrl(
                displayUrl.slice(0, input.selectionStart ?? displayUrl.length) +
                  event.clipboardData.getData('text') +
                  displayUrl.slice(input.selectionEnd ?? displayUrl.length),
              );
            }}
            size="lg"
            required
            disabled={blocked}
          />
          <Button className={styles.submit} type="submit" size="lg" disabled={blocked}>
            Анализировать
          </Button>
        </div>
        <p className={styles.hint} id="repository-hint">
          Поддерживаются публичные репозитории GitHub
        </p>
        <div className={styles.feedback}>
          {submission.isChecking && (
            <Message variant="info">Проверяем доступность репозитория</Message>
          )}
          {moved && (
            <Message variant="info">
              Репозиторий перемещен: {moved.owner}/{moved.name}
            </Message>
          )}
          {confirmation && (
            <Message variant="success">Репозиторий доступен. URL прошёл проверку.</Message>
          )}
          <FeedbackMessage view={launchFeedback} />
          {submission.restoreError && (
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
          )}
          {sessionError && (
            <Message
              variant="error"
              actions={
                <>
                  <ButtonLink to="/login" variant="secondary">
                    Войти
                  </ButtonLink>
                  <GuestAction />
                </>
              }
            >
              {error.code === 'COOKIE_REQUIRED' ? error.message : 'Сессия истекла. Войдите снова'}
            </Message>
          )}
          {fieldError && (
            <div id="repository-error">
              <Message variant="error">{fieldError}</Message>
            </div>
          )}
        </div>
      </form>
    </section>
  );
}

export default function RepositoryInputPage() {
  const location = useLocation();
  const auth = useAuth();
  return (
    <PageLayout centered>
      <RepositoryForm
        key={
          (location.state?.newAnalysis || location.state?.repositoryUrl ? location.key : '/') +
          '/' +
          (auth?.revision ?? 0)
        }
      />
    </PageLayout>
  );
}
