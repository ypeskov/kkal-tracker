import { ProfileData } from '@/types/profile'
import { SessionUser } from '@/types/auth'
import { apiFetch, login, logout, restoreSession, RefreshOutcome } from './client'

interface LoginRequest {
  email: string
  password: string
}

interface RegisterRequest {
  email: string
  password: string
  language_code: string
}

interface RegisterResponse {
  message: string
  email: string
}

interface ActivationResponse {
  message: string
}

// The session itself (tokens, refresh, logout) lives in ./client; this service is the auth API of the pages
class AuthService {
  // Stores the access token in memory; the browser stores the refresh cookie
  login = (credentials: LoginRequest): Promise<SessionUser> => login(credentials)

  // At app start: a new access token from the refresh cookie, if the browser still has a session
  restoreSession = (): Promise<RefreshOutcome> => restoreSession()

  // Ends the session on the server and in every tab of this browser
  logout = (): Promise<void> => logout()

  getCurrentUser = async (): Promise<ProfileData> => {
    const response = await apiFetch('/api/auth/me')

    if (!response.ok) {
      throw new Error('Failed to get current user')
    }

    return response.json()
  }

  async register(data: RegisterRequest): Promise<RegisterResponse> {
    const response = await fetch('/api/auth/register', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
      },
      body: JSON.stringify(data),
    })

    if (!response.ok) {
      const errorData = await response.json().catch(() => ({}))
      throw new Error(errorData.message || 'Registration failed')
    }

    return response.json()
  }

  async activate(token: string): Promise<ActivationResponse> {
    const response = await fetch(`/api/auth/activate/${token}`, {
      method: 'GET',
    })

    if (!response.ok) {
      const errorData = await response.json().catch(() => ({}))
      throw new Error(errorData.message || 'Activation failed')
    }

    return response.json()
  }
}

export const authService = new AuthService()
