import { useState, useEffect, useCallback } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import Login from './components/Login';
import SessionUnavailable from './components/SessionUnavailable';
import { authService } from './api/auth';
import { subscribeSession } from './api/client';
import { ingredientService } from './api/ingredients';
// App.css imports removed - using Tailwind CSS
import { router } from './router';
import { RouterProvider } from '@tanstack/react-router';
import i18n from './i18n';
import RegisterPage from './pages/RegisterPage';
import ActivationPage from './pages/ActivationPage';

// Helper function to convert backend language codes to i18n format
const convertLanguageCode = (backendCode: string): string => {
  return backendCode.replace('_', '-');
};

// starting: the refresh at start has not answered yet; unavailable: it failed for another reason than "no session"
type SessionStatus = 'starting' | 'authenticated' | 'anonymous' | 'unavailable';

function App() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<SessionStatus>('starting');
  const [startAttempt, setStartAttempt] = useState(0);
  // The retry button of the unavailable screen was pressed and the new start has not answered yet
  const [isRetryingStart, setIsRetryingStart] = useState(false);
  // The same for the retry of /api/auth/me
  const [isRetryingUser, setIsRetryingUser] = useState(false);
  const [currentPath, setCurrentPath] = useState(window.location.pathname);

  // Nothing cached for one account may be shown to or used for the next one in this tab. clear() also cancels the
  // queries in flight, so their responses are dropped
  const resetClientState = useCallback(() => {
    queryClient.clear();
    ingredientService.clearCache();
  }, [queryClient]);

  // Cleared again at login: a mutation of the previous session that completed after the logout may have written to
  // the cache in its onSuccess
  const startSession = () => {
    resetClientState();
    setStatus('authenticated');
  };

  // The session client has already dropped the token when it reports an end, so a pending Reports settings save of
  // this session is dropped too. An end comes from a logout in this or another tab or from a refresh answered 401;
  // a network error, 429 or 5xx never ends the session
  useEffect(() => subscribeSession((event) => {
    resetClientState();
    if (event === 'accountChanged') {
      // Another tab logged in as someone else: start over with that session
      window.location.reload();
      return;
    }
    setStatus('anonymous');
  }), [resetClientState]);

  // The access token is in memory only: every start (reload, new tab, browser restart) gets one from the refresh
  // cookie before deciding between the app and the login screen
  useEffect(() => {
    let active = true;
    authService.restoreSession()
      .then((outcome) => {
        if (!active) return;
        if (outcome.kind === 'ok') {
          resetClientState();
          setStatus('authenticated');
        } else {
          setStatus(outcome.kind === 'failed' ? 'unavailable' : 'anonymous');
        }
      })
      // The refresh could not run at all (e.g. Web Locks refused the request): never stay on the loading screen
      .catch((error: unknown) => {
        console.warn('Session check failed', error);
        if (active) setStatus('unavailable');
      })
      .finally(() => {
        if (active) setIsRetryingStart(false);
      });
    return () => {
      active = false;
    };
  }, [startAttempt, resetClientState]);

  // The unavailable screen stays, with the button disabled, until the new start answers
  const retryStart = () => {
    setIsRetryingStart(true);
    setStartAttempt((attempt) => attempt + 1);
  };

  // A refetch of a failed query without data is "pending" again (the loading screen): the retry keeps the unavailable
  // screen with the button disabled until the refetch, with its own retries, is over
  const retryUser = () => {
    setIsRetryingUser(true);
    void refetchUser().finally(() => setIsRetryingUser(false));
  };

  const logout = useCallback(() => {
    void authService.logout();
  }, []);

  // Track pathname changes
  useEffect(() => {
    const handleLocationChange = () => {
      setCurrentPath(window.location.pathname);
    };

    window.addEventListener('popstate', handleLocationChange);

    // Also track programmatic navigation
    const originalPushState = window.history.pushState;
    const originalReplaceState = window.history.replaceState;

    window.history.pushState = function(...args) {
      originalPushState.apply(window.history, args);
      handleLocationChange();
    };

    window.history.replaceState = function(...args) {
      originalReplaceState.apply(window.history, args);
      handleLocationChange();
    };

    return () => {
      window.removeEventListener('popstate', handleLocationChange);
      window.history.pushState = originalPushState;
      window.history.replaceState = originalReplaceState;
    };
  }, []);

  // A failure here does not end the session (only a refresh answered 401 does): after two more tries (/api/auth/me
  // shares the rate limit of /api/auth with login, register and activation) the retry screen is shown instead
  const { data: user, isError: isUserError, isLoading: isUserLoading, refetch: refetchUser } = useQuery({
    queryKey: ['user'],
    queryFn: authService.getCurrentUser,
    retry: 2,
    enabled: status === 'authenticated',
  });

  // Apply user's language preference when user data is loaded
  useEffect(() => {
    if (user && user.language) {
      const i18nLanguage = convertLanguageCode(user.language);
      if (i18n.language !== i18nLanguage) {
        i18n.changeLanguage(i18nLanguage);
      }
    }
  }, [user]);


  const loadingScreen = (
    <div className="min-h-screen flex items-center justify-center bg-gray-50">
      <div className="text-gray-600 text-lg">{t('common.loading')}</div>
    </div>
  );

  if (status === 'starting' || (status === 'authenticated' && isUserLoading && !isRetryingUser)) {
    return loadingScreen;
  }

  // Check if current path is a public route (register or activate)
  const isPublicRoute = currentPath === '/register' || currentPath.startsWith('/activate/');

  // Render public pages directly without RouterProvider. They need no session, so a failed check does not block them
  if (status !== 'authenticated' && isPublicRoute) {
    if (currentPath === '/register') {
      return <RegisterPage />;
    }
    if (currentPath.startsWith('/activate/')) {
      const token = currentPath.split('/activate/')[1];
      return <ActivationPage token={token} />;
    }
  }

  if (status === 'unavailable') {
    return <SessionUnavailable onRetry={retryStart} retrying={isRetryingStart} />;
  }

  // Show login for unauthenticated users on protected routes
  if (status === 'anonymous') {
    return (
      <div className="min-h-screen bg-gray-100 flex flex-col items-center justify-center">
        <Login onLogin={startSession} />
      </div>
    );
  }

  if (!user) {
    return isUserError || isRetryingUser
      ? <SessionUnavailable onRetry={retryUser} retrying={isRetryingUser} />
      : loadingScreen;
  }

  // Show app for authenticated users
  return (
    <div className="min-h-screen bg-gray-100">
      <RouterProvider router={router} context={{ user, onLogout: logout }} />
    </div>
  );
}

export default App;