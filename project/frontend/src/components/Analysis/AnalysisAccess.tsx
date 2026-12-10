import { Fragment, useEffect, useRef, useState, type ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import { Button, Message } from '@/components';
import { GuestAction } from '@/components/Auth/GuestAction';
import { ButtonLink } from '@/components/Button/ButtonLink';
import { ApiError } from '@/services/api';
import { authService, type SessionContext } from '@/services/authService';
import { reportReturnTo, SESSION_CHANGED, SESSION_REVISION } from '@/lib/authNavigation';
import { isSessionError } from '@/lib/analysisView';

export function AnalysisAccess({ children }: { children: ReactNode }) {
  const { pathname } = useLocation();
  const reportRoute = pathname.startsWith('/report');
  const [access, setAccess] = useState<{
    kind: 'checking' | 'ready' | 'error' | 'denied';
    context: string | null;
    expired?: boolean;
    conceal?: boolean;
  }>({ kind: 'checking', context: null });
  const retryRef = useRef<() => void>(() => {});
  useEffect(() => {
    let active = true;
    let controller: AbortController | null = null;
    let expiryTimer: ReturnType<typeof setTimeout> | undefined;
    let sequence = 0;
    let confirmedExpiry: number | null = null;
    let checkedSession = false;
    const check = async (conceal = false) => {
      if (controller) {
        if (conceal) setAccess((old) => ({ ...old, conceal: true }));
        return;
      }
      const current = ++sequence;
      controller = new AbortController();
      setAccess((old) => ({ ...old, kind: 'checking', conceal: old.conceal || conceal }));
      try {
        const session: SessionContext = await authService.getSessionContext(
          AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)]),
        );
        if (!active || sequence !== current) return;
        clearTimeout(expiryTimer);
        if (!session.account && !session.guest) {
          confirmedExpiry = null;
          setAccess({ kind: 'denied', context: null, expired: checkedSession });
          return;
        }
        checkedSession = true;
        const expiry = Math.min(
          ...[session.account, session.guest]
            .filter((x) => x !== null)
            .map((x) => Date.parse(x.expires_at)),
        );
        const remaining = expiry - Date.now();
        if (!Number.isFinite(remaining) || remaining <= 0) {
          confirmedExpiry = null;
          setAccess({ kind: 'denied', context: null, expired: true });
          return;
        }
        confirmedExpiry = expiry;
        setAccess({ kind: 'ready', context: JSON.stringify(session) });
        expiryTimer = setTimeout(() => changed(), Math.min(remaining, 2_147_483_647));
      } catch (error) {
        if (!active || sequence !== current) return;
        const expired = confirmedExpiry !== null && Date.now() >= confirmedExpiry;
        const denied =
          error instanceof ApiError &&
          (isSessionError(error.code) ||
            error.code === 'FORBIDDEN' ||
            error.status === 401 ||
            error.status === 403);
        if (expired || denied) {
          clearTimeout(expiryTimer);
          confirmedExpiry = null;
          setAccess({
            kind: 'denied',
            context: null,
            expired:
              expired ||
              checkedSession ||
              (error instanceof ApiError && error.code === 'SESSION_EXPIRED'),
          });
        } else {
          setAccess((old) => ({ ...old, kind: 'error', conceal: false }));
        }
      } finally {
        if (sequence === current) controller = null;
      }
    };
    const resume = () => {
      if (document.visibilityState !== 'hidden') void check();
    };
    const visibility = () => {
      if (document.visibilityState !== 'hidden') void check(true);
    };
    const changed = () => {
      clearTimeout(expiryTimer);
      confirmedExpiry = null;
      sequence += 1;
      controller?.abort();
      controller = null;
      setAccess({ kind: 'checking', context: null });
      void check();
    };
    const storage = (event: StorageEvent) => {
      if (event.key === SESSION_REVISION) changed();
    };
    retryRef.current = () => void check();
    window.addEventListener('focus', resume);
    window.addEventListener('online', resume);
    window.addEventListener('storage', storage);
    window.addEventListener(SESSION_CHANGED, changed);
    document.addEventListener('visibilitychange', visibility);
    queueMicrotask(() => {
      if (active) void check();
    });
    return () => {
      active = false;
      controller?.abort();
      clearTimeout(expiryTimer);
      window.removeEventListener('focus', resume);
      window.removeEventListener('online', resume);
      window.removeEventListener('storage', storage);
      window.removeEventListener(SESSION_CHANGED, changed);
      document.removeEventListener('visibilitychange', visibility);
    };
  }, []);
  return (
    <>
      {access.context && (
        <div hidden={access.conceal} aria-busy={access.kind === 'checking'}>
          <Fragment key={access.context}>{children}</Fragment>
        </div>
      )}
      {access.kind === 'error' && (
        <Message
          variant="warning"
          actions={
            <Button variant="secondary" onClick={() => retryRef.current()}>
              Повторить проверку доступа
            </Button>
          }
        >
          Не удалось проверить сессию
        </Message>
      )}
      {access.kind === 'denied' && (
        <Message
          variant="error"
          actions={
            <>
              <ButtonLink
                to="/login"
                variant="secondary"
                state={{ returnTo: reportReturnTo(pathname), expired: access.expired }}
              >
                Войти
              </ButtonLink>
              <GuestAction />
            </>
          }
        >
          {reportRoute && !access.expired
            ? 'Войдите, чтобы открыть отчёт'
            : 'Сессия истекла. Войдите снова'}
        </Message>
      )}
    </>
  );
}
