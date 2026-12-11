import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { ApiError } from '@/services/api';
import { authService, type SessionInfo } from '@/services/authService';
import {
  ACCOUNT_CONTEXT,
  LOGOUT_PENDING,
  SESSION_CHANGED,
  SESSION_REVISION,
  notifySessionChanged,
} from '@/lib/authNavigation';
import { AuthContext } from './AuthContext';
import { clearHistoryView } from '@/lib/historyView';

function rememberLogoutPending(pending: boolean) {
  try {
    if (pending) localStorage.setItem(LOGOUT_PENDING, '1');
    else localStorage.removeItem(LOGOUT_PENDING);
  } catch {
    return;
  }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [account, setAccount] = useState<SessionInfo | null>(null);
  const [checking, setChecking] = useState(true);
  const [expired, setExpired] = useState(false);
  const [unavailable, setUnavailable] = useState(false);
  const accountSeen = useRef(false);
  const checkRef = useRef<() => void>(() => {});
  const [revision, setRevision] = useState(0);
  const [logoutState, setLogoutState] = useState<'idle' | 'pending' | 'error'>(() => {
    try {
      return localStorage.getItem(LOGOUT_PENDING) ? 'error' : 'idle';
    } catch {
      return 'idle';
    }
  });
  const pendingLogout = useRef(false);

  useEffect(() => {
    if (logoutState !== 'idle') return;
    let controller: AbortController | undefined;
    let expiry: ReturnType<typeof setTimeout> | undefined;
    const check = async () => {
      checkRef.current = () => {};
      controller?.abort();
      const request = new AbortController();
      controller = request;
      setChecking(true);
      try {
        const { account: current } = await authService.getSessionContext(request.signal);
        if (request.signal.aborted) return;
        clearTimeout(expiry);
        const remaining = current ? Date.parse(current.expires_at) - Date.now() : 0;
        if (remaining <= 0) clearHistoryView();
        setAccount(remaining > 0 ? current : null);
        setUnavailable(false);
        let hadAccount = accountSeen.current;
        try {
          if (current) sessionStorage.setItem(ACCOUNT_CONTEXT, '1');
          hadAccount ||= sessionStorage.getItem(ACCOUNT_CONTEXT) === '1';
        } catch {
          // In-memory tracking still applies when storage is disabled.
        }
        accountSeen.current = hadAccount;
        setExpired(hadAccount && remaining <= 0);
        if (remaining > 0) {
          expiry = setTimeout(
            () => {
              clearHistoryView();
              setAccount(null);
              setExpired(true);
              void check();
            },
            Math.min(remaining, 2_147_483_647),
          );
        }
      } catch (error) {
        if (request.signal.aborted) return;
        if (
          error instanceof ApiError &&
          ['SESSION_EXPIRED', 'SESSION_REQUIRED'].includes(error.code)
        ) {
          clearHistoryView();
          setAccount(null);
          setExpired(true);
          setUnavailable(false);
        } else setUnavailable(true);
      } finally {
        if (!request.signal.aborted) setChecking(false);
      }
    };
    const resume = () => {
      if (document.visibilityState !== 'hidden') void check();
    };
    const changed = () => {
      try {
        accountSeen.current = sessionStorage.getItem(ACCOUNT_CONTEXT) === '1';
      } catch {
        // Storage may be disabled.
      }
      clearHistoryView();
      setAccount(null);
      setRevision((value) => value + 1);
      void check();
    };
    const storage = (event: StorageEvent) => {
      if (event.key === SESSION_REVISION) changed();
    };
    checkRef.current = () => void check();
    void check();
    window.addEventListener(SESSION_CHANGED, changed);
    window.addEventListener('storage', storage);
    window.addEventListener('focus', resume);
    document.addEventListener('visibilitychange', resume);
    return () => {
      controller?.abort();
      clearTimeout(expiry);
      window.removeEventListener(SESSION_CHANGED, changed);
      window.removeEventListener('storage', storage);
      window.removeEventListener('focus', resume);
      document.removeEventListener('visibilitychange', resume);
    };
  }, [logoutState]);

  useEffect(() => {
    const syncLogout = (event: StorageEvent) => {
      if (event.key !== LOGOUT_PENDING) return;
      clearHistoryView();
      setAccount(null);
      if (event.newValue) {
        setLogoutState('error');
      } else if (!pendingLogout.current) {
        accountSeen.current = false;
        try {
          sessionStorage.removeItem(ACCOUNT_CONTEXT);
        } catch {
          // Storage may be disabled.
        }
        setExpired(false);
        setChecking(true);
        setRevision((value) => value + 1);
        setLogoutState('idle');
      }
    };
    window.addEventListener('storage', syncLogout);
    return () => window.removeEventListener('storage', syncLogout);
  }, []);

  const logout = useCallback(async () => {
    if (pendingLogout.current) return false;
    pendingLogout.current = true;
    clearHistoryView();
    setAccount(null);
    setLogoutState('pending');
    rememberLogoutPending(true);
    try {
      await authService.logout();
      rememberLogoutPending(false);
      accountSeen.current = false;
      try {
        sessionStorage.removeItem(ACCOUNT_CONTEXT);
      } catch {
        // Storage may be disabled.
      }
      setExpired(false);
      setLogoutState('idle');
      notifySessionChanged();
      return true;
    } catch {
      setLogoutState('error');
      return false;
    } finally {
      pendingLogout.current = false;
    }
  }, []);

  const recheck = useCallback(() => checkRef.current(), []);
  return (
    <AuthContext.Provider
      value={{ account, checking, unavailable, recheck, expired, revision, logoutState, logout }}
    >
      {children}
    </AuthContext.Provider>
  );
}
