import type { SessionResponse, SessionUser } from '@/types/auth';

// The web session of this tab and the one way to call an authenticated route (apiFetch).
//
// - The access token (15 minutes) lives in this module only, never in web storage. The refresh token is an HttpOnly
//   cookie with Path=/api/auth: scripts never see it, the browser sends it to login / refresh / logout only.
// - A 401 of a request runs one refresh (shared by every request of the tab that fails meanwhile) and repeats the
//   request once. Only a 401 of the refresh itself ends the session; a network error, 429 or 5xx leaves it alone.
// - Tabs of one browser share the cookie. Login, refresh and logout run one at a time across the tabs (Web Locks),
//   so a tab never sends a cookie that another tab has just rotated twice; a tab announces its new token and its
//   logout on a BroadcastChannel, so the other tabs use that token and leave the session with it.

export type SessionEvent =
  // The session is over (logout in this or another tab, refresh 401): show the login screen, clear the caches
  | 'ended'
  // The cookie now belongs to another account than the one this tab shows: nothing cached may be used any more
  | 'accountChanged';

export type RefreshOutcome =
  | { kind: 'ok'; user: SessionUser }
  // 401: there is no session (any more)
  | { kind: 'ended' }
  // The refresh answered with another user than the tab's
  | { kind: 'accountChanged' }
  // Network error, timeout, 403, 429, 5xx, an unexpected body: the session is not ended
  | { kind: 'failed' };

type RefreshResult =
  | { kind: 'token'; session: SessionResponse }
  | { kind: 'ended' }
  | { kind: 'failed' };

type ChannelMessage =
  | { type: 'session'; session: SessionResponse }
  | { type: 'logout'; at: number };

const LOCK_NAME = 'kkal-tracker-session';
const CHANNEL_NAME = 'kkal-tracker-session';
// A hung cookie request must not hold the lock of every tab for long
const COOKIE_REQUEST_TIMEOUT_MS = 15_000;
// Written by releases before the refresh-token sessions; removed at start
const LEGACY_TOKEN_KEY = 'token';
// The refresh at start is repeated after these pauses before the retry screen: tabs restored together at a browser
// start can hit a rate limit for a moment
const START_RETRY_DELAYS_MS = [1_000, 2_000];
// A start attempt gives up sooner than other cookie requests: the user is looking at the loading screen
const START_ATTEMPT_TIMEOUT_MS = 5_000;
// The longest the start waits (attempts, pauses and waiting for the lock of other tabs) before the retry screen
const START_DEADLINE_MS = 20_000;

let accessToken: string | null = null;
let sessionUser: SessionUser | null = null;
// Changes whenever a session of this tab starts or ends, never on a token refresh: the identity of the session
let sessionEpoch = 0;
// When the current session of this tab started (Date.now()): a logout of another tab that is older ended an earlier
// session, not this one
let sessionStartedAt = 0;
let refreshInFlight: Promise<RefreshOutcome> | null = null;
// The last session another tab shared and when it arrived: a refresh of this tab that began earlier uses it instead
// of rotating the cookie once more (also at start, before this tab has a session)
let lastShared: { session: SessionResponse; receivedAt: number } | null = null;

const listeners = new Set<(event: SessionEvent) => void>();

const isSessionUser = (value: unknown): value is SessionUser =>
  typeof value === 'object' && value !== null &&
  typeof (value as SessionUser).id === 'number' && typeof (value as SessionUser).email === 'string';

const parseSession = (value: unknown): SessionResponse | null => {
  const data = value as Partial<SessionResponse> | null;
  if (typeof data !== 'object' || data === null) return null;
  if (typeof data.token !== 'string' || data.token === '' || !isSessionUser(data.user)) return null;
  return { token: data.token, user: { id: data.user.id, email: data.user.email } };
};

const parseMessage = (value: unknown): ChannelMessage | null => {
  const data = value as Partial<ChannelMessage> | null;
  if (typeof data !== 'object' || data === null) return null;
  if (data.type === 'logout' && typeof data.at === 'number') return { type: 'logout', at: data.at };
  if (data.type === 'session') {
    const session = parseSession(data.session);
    if (session !== null) return { type: 'session', session };
  }
  return null;
};

const emit = (event: SessionEvent) => {
  listeners.forEach((listener) => listener(event));
};

const beginLocal = (session: SessionResponse) => {
  accessToken = session.token;
  sessionUser = session.user;
  sessionEpoch++;
  sessionStartedAt = Date.now();
};

const endLocal = () => {
  accessToken = null;
  sessionUser = null;
  sessionEpoch++;
};

// BroadcastChannel is same-origin only. Without it (very old browsers) the other tabs notice a logout at their next
// refresh, at most 15 minutes later
const channel = typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel(CHANNEL_NAME);

const broadcast = (message: ChannelMessage) => {
  channel?.postMessage(message);
};

channel?.addEventListener('message', (event: MessageEvent) => {
  const message = parseMessage(event.data);
  if (message === null) return;
  lastShared = message.type === 'session' ? { session: message.session, receivedAt: Date.now() } : null;
  // A tab without a session (starting, login screen) only acts on its own login or refresh
  if (sessionUser === null) return;

  if (message.type === 'logout') {
    // A session that started in the same millisecond as the logout started after it (login waits for the lock)
    if (message.at > sessionStartedAt) {
      endLocal();
      emit('ended');
    }
    return;
  }
  if (message.session.user.id !== sessionUser.id) {
    endLocal();
    emit('accountChanged');
    return;
  }
  // The same session: the newest token saves this tab a refresh of its own
  accessToken = message.session.token;
});

// The cookie routes of all tabs one at a time. Web Locks need a secure context: over plain HTTP (the dev server by
// IP) the order holds within this tab only, and the server's 10 s grace window covers two tabs refreshing together
let localQueue: Promise<unknown> = Promise.resolve();

function withSessionLock<T>(task: () => Promise<T>): Promise<T> {
  // navigator.locks is undefined outside a secure context, although the DOM types declare it
  const locks = (navigator as Partial<Navigator>).locks;
  if (locks) {
    return locks.request(LOCK_NAME, task);
  }
  const run = localQueue.then(task, task);
  localQueue = run.catch(() => undefined);
  return run;
}

const postCookieRoute = (
  path: string,
  body?: unknown,
  timeoutMs: number = COOKIE_REQUEST_TIMEOUT_MS,
): Promise<Response> =>
  fetch(path, {
    method: 'POST',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    cache: 'no-store',
    signal: AbortSignal.timeout(timeoutMs),
  });

async function requestRefresh(
  failedToken: string | null,
  requestedAt: number,
  timeoutMs: number,
): Promise<RefreshResult> {
  // The token that failed was replaced while this tab waited for the lock (another tab refreshed and shared it, or a
  // refresh of this tab completed): no need to rotate the cookie again
  if (accessToken !== null && accessToken !== failedToken && sessionUser !== null) {
    return { kind: 'token', session: { token: accessToken, user: sessionUser } };
  }
  // Another tab refreshed or logged in after this refresh was asked for: its token comes from the current cookie
  if (lastShared !== null && lastShared.receivedAt >= requestedAt && lastShared.session.token !== failedToken) {
    return { kind: 'token', session: lastShared.session };
  }
  try {
    const response = await postCookieRoute('/api/auth/refresh', undefined, timeoutMs);
    // Only this answer means "no session": the server cleared the cookie
    if (response.status === 401) return { kind: 'ended' };
    if (!response.ok) return { kind: 'failed' };
    const session = parseSession(await response.json());
    return session === null ? { kind: 'failed' } : { kind: 'token', session };
  } catch {
    return { kind: 'failed' };
  }
}

function applyRefresh(result: RefreshResult, epoch: number): RefreshOutcome {
  // This tab logged out (or in) while the refresh ran: its answer belongs to the earlier state
  if (epoch !== sessionEpoch) return { kind: 'ended' };

  if (result.kind === 'failed') return result;
  if (result.kind === 'ended') {
    if (sessionUser !== null) {
      endLocal();
      emit('ended');
    }
    return result;
  }

  const { session } = result;
  if (sessionUser !== null && session.user.id !== sessionUser.id) {
    // Another tab logged in as someone else: the new token is not used for this tab's data
    endLocal();
    emit('accountChanged');
    return { kind: 'accountChanged' };
  }
  if (sessionUser === null) {
    beginLocal(session);
  } else {
    accessToken = session.token;
  }
  broadcast({ type: 'session', session });
  return { kind: 'ok', user: session.user };
}

// Obtains a new access token from the refresh cookie. At most one refresh per tab is in flight: callers that come
// while one runs get its outcome. failedToken is the token a request was refused with
export function refreshSession(
  failedToken: string | null = accessToken,
  timeoutMs: number = COOKIE_REQUEST_TIMEOUT_MS,
): Promise<RefreshOutcome> {
  if (refreshInFlight !== null) return refreshInFlight;
  const epoch = sessionEpoch;
  const requestedAt = Date.now();
  refreshInFlight = withSessionLock(async (): Promise<RefreshOutcome> => {
    // This tab logged out (or in) while the refresh waited for the lock: do not present the cookie for the old state
    if (epoch !== sessionEpoch) return { kind: 'ended' };
    return applyRefresh(await requestRefresh(failedToken, requestedAt, timeoutMs), epoch);
  })
    .finally(() => {
      refreshInFlight = null;
    });
  return refreshInFlight;
}

// At app start: the session survives reloads and browser restarts in the cookie, the access token does not. A
// failure other than 401 is tried again a few times; after START_DEADLINE_MS in all the start reports a failure.
// Rejects only when the refresh cannot run at all (e.g. Web Locks refusing the request)
export async function restoreSession(): Promise<RefreshOutcome> {
  try {
    sessionStorage.removeItem(LEGACY_TOKEN_KEY);
  } catch {
    // Storage disabled: nothing to remove
  }
  let expired = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const deadline = new Promise<RefreshOutcome>((resolve) => {
    timer = setTimeout(() => {
      expired = true;
      resolve({ kind: 'failed' });
    }, START_DEADLINE_MS);
  });
  const attempts = async (): Promise<RefreshOutcome> => {
    for (let attempt = 0; ; attempt++) {
      const outcome = await refreshSession(null, START_ATTEMPT_TIMEOUT_MS);
      // After the deadline no further attempt starts; a refresh still running may yet start the session in the
      // background, and the retry button then finds it
      if (outcome.kind !== 'failed' || expired || attempt >= START_RETRY_DELAYS_MS.length) return outcome;
      await new Promise((resolve) => setTimeout(resolve, START_RETRY_DELAYS_MS[attempt]));
      if (expired) return outcome;
    }
  };
  try {
    return await Promise.race([attempts(), deadline]);
  } finally {
    clearTimeout(timer);
  }
}

// Thrown by login for any refusal; the login form shows one generic message
export class LoginError extends Error {
  readonly status: number;

  constructor(status: number) {
    super('Login failed');
    this.name = 'LoginError';
    this.status = status;
  }
}

export function login(credentials: { email: string; password: string }): Promise<SessionUser> {
  return withSessionLock(async () => {
    const response = await postCookieRoute('/api/auth/login', credentials);
    if (!response.ok) throw new LoginError(response.status);
    const session = parseSession(await response.json());
    if (session === null) throw new LoginError(response.status);

    beginLocal(session);
    // Tabs of another account reset; tabs of this account take the token
    broadcast({ type: 'session', session });
    return session.user;
  });
}

// Ends the session in this tab at once (the login screen does not wait for the network), then on the server and in
// the other tabs. Best effort on the server: unreachable, the cookie stays until it expires or the next login
export async function logout(): Promise<void> {
  endLocal();
  emit('ended');
  await withSessionLock(async () => {
    broadcast({ type: 'logout', at: Date.now() });
    try {
      await postCookieRoute('/api/auth/logout');
    } catch {
      // Network error or timeout: this tab is logged out all the same
    }
  });
}

// The identity of the current session of this tab: unchanged by token refreshes, different after a logout or a login
// (also as the same user). null without a session
export function getSessionId(): number | null {
  return sessionUser === null ? null : sessionEpoch;
}

export function subscribeSession(listener: (event: SessionEvent) => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const withBearer = (init: RequestInit, token: string): RequestInit => {
  const headers = new Headers(init.headers);
  headers.set('Authorization', `Bearer ${token}`);
  return { ...init, headers };
};

// Thrown by apiFetch when the tab has no session: the request is not sent without a token
export class NoSessionError extends Error {
  constructor() {
    super('Not logged in');
    this.name = 'NoSessionError';
  }
}

/**
 * fetch for a route behind the Bearer check. Returns the response like fetch, so the callers keep their own error
 * handling. A 401 is answered with one refresh and one repeat of the request (the body must be one that can be sent
 * twice, e.g. a string); when the refresh does not give a token of the same session, the original 401 is returned
 */
export async function apiFetch(input: string, init: RequestInit = {}): Promise<Response> {
  // Right after the start the token is not there yet: wait for the refresh instead of sending none
  if (accessToken === null && refreshInFlight !== null) await refreshInFlight;
  const token = accessToken;
  const epoch = sessionEpoch;
  if (token === null) throw new NoSessionError();

  const response = await fetch(input, withBearer(init, token));
  // A request of a session that ended meanwhile does not revive it
  if (response.status !== 401 || epoch !== sessionEpoch) return response;

  const outcome = await refreshSession(token);
  if (outcome.kind !== 'ok' || epoch !== sessionEpoch || accessToken === null) return response;
  // Once: a second 401 is returned as it is
  return fetch(input, withBearer(init, accessToken));
}
