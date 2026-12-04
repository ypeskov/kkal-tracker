// The user of a session, as login and refresh return it
export interface SessionUser {
  id: number;
  email: string;
}

// The answer of POST /api/auth/login and POST /api/auth/refresh: an access token (15 minutes) and its user. The
// refresh token travels in an HttpOnly cookie that scripts never see
export interface SessionResponse {
  token: string;
  user: SessionUser;
}
