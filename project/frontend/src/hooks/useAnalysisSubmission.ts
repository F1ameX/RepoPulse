import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from '@/services/api';
import { authService } from '@/services/authService';
import { repositoryService } from '@/services/repositoryService';
import type { CreateAnalysisResponse, ValidatedRepository } from '@/types';
import { URL_MESSAGES, validateRepositoryUrl } from '@/lib/repositoryUrl';
import { safeMessage } from '@/lib/apiErrors';
import { ACCOUNT_CONTEXT, COOKIE_REQUIRED } from '@/lib/authNavigation';

const STORAGE_KEY = 'repopulse.pending-submission';

const UNKNOWN_AFTER_MS = 35_000;
export const REPOSITORY_CHECK_FAILED =
  'Не удалось проверить доступность репозитория. Повторите попытку позже';

export const isRepositoryCheckError = (code: string) =>
  [
    'REPOSITORY_CHECK_FAILED',
    'UPSTREAM_TIMEOUT',
    'UPSTREAM_RATE_LIMITED',
    'REPOSITORY_NOT_FOUND_OR_PRIVATE',
  ].includes(code);

function isTemporaryCode(code: string): boolean {
  return (
    code === 'UPSTREAM_RATE_LIMITED' ||
    code === 'UPSTREAM_TIMEOUT' ||
    code === 'NETWORK_ERROR' ||
    code === 'AUTH_UNAVAILABLE' ||
    code === 'INTERNAL_ERROR'
  );
}

export type SubmissionState =
  | { kind: 'idle' }
  | { kind: 'submitting'; requestId: string; originalUrl: string }
  | { kind: 'unknown'; requestId: string; originalUrl: string; since: string }
  | {
      kind: 'temporary-error';
      requestId: string;
      originalUrl: string;
      message: string;
    }
  | {
      kind: 'confirmed-error';
      requestId: string;
      originalUrl: string;
      message: string;
      code: string;
    }
  | {
      kind: 'accepted';
      outcome: 'accepted' | 'reused';
      requestId: string;
      originalUrl: string;
      analysisId: string;
      reportId: string | null;
    };

interface SubmissionPayload {
  requestId: string;
  url: string;
  context?: string;
  check?: boolean;
  sent?: boolean;
  movedTo?: string;
  expectedGitHubId?: string;
}

export interface UseAnalysisSubmissionOptions {
  onAccepted?: (response: CreateAnalysisResponse, movedTo?: string) => void;
  minValidationNoticeMs?: number;
  allowGuestCreation?: boolean;
  requireAccount?: boolean;
  scope?: string;
}

export function useAnalysisSubmission(options?: UseAnalysisSubmissionOptions) {
  const [state, setState] = useState<SubmissionState>({ kind: 'idle' });

  const [validated, setValidated] = useState<ValidatedRepository | null>(null);
  const [isChecking, setIsChecking] = useState(false);
  const {
    allowGuestCreation = false,
    requireAccount = false,
    scope = '/',
    minValidationNoticeMs = 0,
  } = options ?? {};
  const storageKey = scope === '/' ? STORAGE_KEY : STORAGE_KEY + ':' + scope;
  const [restoreError, setRestoreError] = useState(false);
  const [restoreAttempt, setRestoreAttempt] = useState(0);
  const [isRestoring, setIsRestoring] = useState(() => {
    try {
      return sessionStorage.getItem(storageKey) !== null;
    } catch {
      return false;
    }
  });
  const attemptRef = useRef(0);
  const inFlightRef = useRef(false);
  const timerRef = useRef<number | null>(null);
  const payloadRef = useRef<SubmissionPayload | null>(null);
  const controllerRef = useRef<AbortController | null>(null);

  useEffect(() => {
    let active = true;
    const controller = new AbortController();
    const restore = async () => {
      let foundSavedRequest = false;
      try {
        const payload = JSON.parse(
          sessionStorage.getItem(storageKey) ?? 'null',
        ) as SubmissionPayload | null;
        if (
          !payload ||
          typeof payload.requestId !== 'string' ||
          typeof payload.url !== 'string' ||
          typeof payload.context !== 'string'
        )
          return;
        foundSavedRequest = true;
        const session = await authService.getSessionContext(controller.signal);
        if (!active || payloadRef.current) return;
        if (JSON.stringify(session) !== payload.context || (!session.account && !session.guest)) {
          sessionStorage.removeItem(storageKey);
          return;
        }
        payloadRef.current = { ...payload, sent: true };
        setState({
          kind: 'unknown',
          requestId: payload.requestId,
          originalUrl: payload.url,
          since: new Date().toISOString(),
        });
      } catch {
        if (active && foundSavedRequest) setRestoreError(true);
      } finally {
        if (active) setIsRestoring(false);
      }
    };
    void restore();
    return () => {
      active = false;
      controller.abort();
    };
  }, [restoreAttempt, storageKey]);

  const retryRestore = useCallback(() => {
    setRestoreError(false);
    setIsRestoring(true);
    setRestoreAttempt((attempt) => attempt + 1);
  }, []);

  const onAcceptedRef = useRef(options?.onAccepted);
  useEffect(() => {
    onAcceptedRef.current = options?.onAccepted;
  });

  const clearTimer = useCallback(() => {
    if (timerRef.current != null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  useEffect(
    () => () => {
      clearTimer();
      attemptRef.current += 1;
      controllerRef.current?.abort();
    },
    [clearTimer],
  );

  const run = useCallback(
    async (payload: SubmissionPayload) => {
      if (inFlightRef.current) return;

      inFlightRef.current = true;
      clearTimer();
      const attempt = ++attemptRef.current;
      payloadRef.current = payload;

      controllerRef.current?.abort();
      const controller = new AbortController();
      controllerRef.current = controller;
      const revalidate = !!payload.check && !payload.sent;
      let validatedAt: number | undefined;
      setIsChecking(revalidate);

      setState({
        kind: 'submitting',
        requestId: payload.requestId,
        originalUrl: payload.url,
      });

      timerRef.current = window.setTimeout(() => {
        if (attemptRef.current !== attempt) return;
        attemptRef.current += 1;
        controller.abort();
        inFlightRef.current = false;
        setIsChecking(false);
        setState({
          kind: 'unknown',
          requestId: payload.requestId,
          originalUrl: payload.url,
          since: new Date().toISOString(),
        });
      }, UNKNOWN_AFTER_MS);

      try {
        if (revalidate) {
          const validation = validateRepositoryUrl(payload.url);
          if (!validation.ok) throw new ApiError(validation.code, validation.message);
        }
        let session = await authService.getSessionContext(controller.signal);
        if (attemptRef.current !== attempt) return;
        let accountRequired = requireAccount;
        try {
          accountRequired ||= sessionStorage.getItem(ACCOUNT_CONTEXT) === '1';
        } catch {
          // Use the current account state when storage is disabled.
        }
        if (!session.account && (accountRequired || (payload.context && !session.guest))) {
          throw new ApiError('SESSION_EXPIRED', '');
        }
        if (!session.account && !session.guest && revalidate && allowGuestCreation) {
          await authService.createGuestSession(controller.signal);
          if (attemptRef.current !== attempt) return;
          session = await authService.getSessionContext(controller.signal);
          if (attemptRef.current !== attempt) return;
          if (!session.account && !session.guest) throw new ApiError('COOKIE_REQUIRED', '');
        }

        const context = JSON.stringify(session);

        if (
          (!session.account && !session.guest) ||
          (payload.context && payload.context !== context)
        )
          throw new ApiError('SESSION_EXPIRED', '');
        payload.context = context;

        if (revalidate) {
          const checked = await repositoryService.validateRepository(
            payload.url,
            controller.signal,
          );
          if (attemptRef.current !== attempt) return;
          payload.expectedGitHubId = checked.repository.github_id;
          setValidated(checked);
          validatedAt = performance.now();
          payload.movedTo = checked?.moved_from
            ? checked.repository.owner + '/' + checked.repository.name
            : undefined;
        }
        setIsChecking(false);
        payload.sent = true;
        try {
          sessionStorage.setItem(storageKey, JSON.stringify(payload));
        } catch {
          /* Storage may be unavailable. */
        }
        const response = await repositoryService.createAnalysis(
          {
            repository_url: payload.url,
            request_id: payload.requestId,
            ...(payload.expectedGitHubId ? { expected_github_id: payload.expectedGitHubId } : {}),
          },
          controller.signal,
        );

        if (attemptRef.current !== attempt) return;
        clearTimer();

        // The request is already confirmed. Only the screen transition waits for the notice.
        if (validatedAt !== undefined) {
          const remaining = minValidationNoticeMs - (performance.now() - validatedAt);
          if (remaining > 0) {
            await new Promise<void>((resolve) => {
              const timer = window.setTimeout(() => {
                controller.signal.removeEventListener('abort', cancel);
                resolve();
              }, remaining);
              const cancel = () => {
                window.clearTimeout(timer);
                resolve();
              };
              controller.signal.addEventListener('abort', cancel, { once: true });
            });
          }
        }

        if (attemptRef.current !== attempt) return;
        inFlightRef.current = false;
        setState({
          kind: 'accepted',
          outcome: response.outcome,
          requestId: payload.requestId,
          originalUrl: payload.url,
          analysisId: response.analysis_id,
          reportId: response.report_id ?? null,
        });
        try {
          sessionStorage.removeItem(storageKey);
        } catch {
          /* Storage may be unavailable. */
        }
        onAcceptedRef.current?.(response, payload.movedTo);
      } catch (error) {
        if (attemptRef.current !== attempt) return;
        clearTimer();
        inFlightRef.current = false;

        setIsChecking(false);
        const errorCode = error instanceof ApiError ? error.code : 'INTERNAL_ERROR';
        if (errorCode === 'REPOSITORY_CHANGED') setValidated(null);
        const code =
          revalidate && !payload.sent && isTemporaryCode(errorCode)
            ? 'REPOSITORY_CHECK_FAILED'
            : errorCode;
        const message =
          code === 'COOKIE_REQUIRED'
            ? COOKIE_REQUIRED
            : Object.hasOwn(URL_MESSAGES, code)
              ? URL_MESSAGES[code as keyof typeof URL_MESSAGES]
              : code === 'REPOSITORY_NOT_FOUND_OR_PRIVATE'
                ? 'Публичный репозиторий недоступен'
                : isRepositoryCheckError(code)
                  ? REPOSITORY_CHECK_FAILED
                  : safeMessage(error);

        if (code === 'NETWORK_ERROR' || code === 'SUBMISSION_PENDING') {
          setState({
            kind: 'unknown',
            requestId: payload.requestId,
            originalUrl: payload.url,
            since: new Date().toISOString(),
          });
        } else if (isTemporaryCode(code) && !isRepositoryCheckError(code)) {
          setState({
            kind: 'temporary-error',
            requestId: payload.requestId,
            originalUrl: payload.url,
            message,
          });
        } else {
          try {
            sessionStorage.removeItem(storageKey);
          } catch {
            /* Storage may be unavailable. */
          }
          setState({
            kind: 'confirmed-error',
            requestId: payload.requestId,
            originalUrl: payload.url,
            message,
            code,
          });
        }
      }
    },
    [allowGuestCreation, clearTimer, minValidationNoticeMs, requireAccount, storageKey],
  );

  const submit = useCallback(
    (url: string, expectedGitHubId?: string) => {
      if (state.kind === 'submitting') return;
      void run({ requestId: crypto.randomUUID(), url, expectedGitHubId });
    },
    [run, state.kind],
  );

  const retrySame = useCallback(() => {
    const payload = payloadRef.current;
    if (!payload) return;
    void run(payload);
  }, [run]);

  const retryNew = useCallback(
    (url: string) => {
      if (inFlightRef.current) return;
      setValidated(null);
      void run({ requestId: crypto.randomUUID(), url, check: true });
    },
    [run],
  );

  const reset = useCallback(() => {
    clearTimer();
    attemptRef.current += 1;
    inFlightRef.current = false;
    controllerRef.current?.abort();
    try {
      sessionStorage.removeItem(storageKey);
    } catch {
      /* Storage may be unavailable. */
    }
    payloadRef.current = null;
    setValidated(null);
    setIsChecking(false);
    setState({ kind: 'idle' });
  }, [clearTimer, storageKey]);

  const originalUrl =
    state.kind === 'submitting' ||
    state.kind === 'unknown' ||
    state.kind === 'temporary-error' ||
    state.kind === 'confirmed-error' ||
    state.kind === 'accepted'
      ? state.originalUrl
      : null;

  return {
    state,
    validated,
    isChecking,
    isRestoring,
    restoreError,
    retryRestore,
    submit,
    retrySame,
    retryNew,
    reset,
    originalUrl,
    hasUnconfirmed: state.kind === 'unknown' || state.kind === 'temporary-error',
    isPending: state.kind === 'submitting',
  };
}
