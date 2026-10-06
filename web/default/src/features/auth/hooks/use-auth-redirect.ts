/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useNavigate } from '@tanstack/react-router'
import i18n from 'i18next'
import { useAuthStore, type AuthBundle, type AuthUser } from '@/stores/auth-store'
import { getSelf } from '@/lib/api'
import type { User } from '@/features/users/types'
import { getSafeAuthRedirect, isServerHandledRedirect } from '../lib/redirect'
import { saveUserId } from '../lib/storage'

function getSavedLanguage(user: User): string | undefined {
  const userData = user as Record<string, unknown>
  if (typeof userData.language === 'string') {
    return userData.language
  }

  if (typeof userData.setting !== 'string') {
    return undefined
  }

  try {
    const setting = JSON.parse(userData.setting) as { language?: unknown }
    return typeof setting.language === 'string' ? setting.language : undefined
  } catch {
    return undefined
  }
}

function isAuthBundle(value: unknown): value is AuthBundle {
  if (!value || typeof value !== 'object') return false
  const bundle = value as Partial<AuthBundle>
  return (
    typeof bundle.access_token === 'string' &&
    bundle.access_token.length > 0 &&
    typeof bundle.access_expires_at === 'number' &&
    !!bundle.user &&
    !!bundle.session
  )
}

function restoreSavedLanguage(user: User): void {
  const savedLang = getSavedLanguage(user)
  if (savedLang && savedLang !== i18n.language) {
    i18n.changeLanguage(savedLang)
  }
}

/**
 * Hook for handling authentication redirects and user data management
 */
export function useAuthRedirect() {
  const navigate = useNavigate()
  const { auth } = useAuthStore()

  /**
   * Handle successful login
   * @param bundle - Session bundle (access_token / session / user) from the
   *                 rc.41+ login response, or partial user data as fallback
   * @param redirectTo - Redirect path after login
   */
  const handleLoginSuccess = async (
    bundle?: (AuthBundle & { id?: number }) | { id?: number } | null,
    redirectTo?: string
  ) => {
    // rc.41+ login responses carry the complete session bundle; apply it
    // directly so the access token is available for immediate requests.
    if (bundle && isAuthBundle(bundle)) {
      auth.setBundle(bundle)
      saveUserId((bundle.user as AuthUser).id)
      restoreSavedLanguage(bundle.user as unknown as User)
    } else {
      // Legacy / partial response: save the user ID if available
      if (bundle?.id) {
        saveUserId(bundle.id)
      }

      // Fetch and set user data
      try {
        const self = await getSelf()
        if (self?.success && self.data) {
          const user = self.data as User
          auth.setUser(user)

          // Update user ID if not already set
          if (user.id) {
            saveUserId(user.id)
          }

          restoreSavedLanguage(user)
        }
      } catch (error) {
        // eslint-disable-next-line no-console
        console.error('Failed to fetch user data:', error)
      }
    }

    const safeRedirect = getSafeAuthRedirect(redirectTo)

    if (safeRedirect && isServerHandledRedirect(safeRedirect)) {
      window.location.assign(safeRedirect)
      return
    }

    // Navigate to target page
    const targetPath = safeRedirect || '/dashboard'
    if (targetPath.includes('?') || targetPath.includes('#')) {
      window.location.assign(targetPath)
      return
    }
    navigate({ to: targetPath, replace: true })
  }

  /**
   * Redirect to 2FA page
   */
  const redirectTo2FA = () => {
    navigate({ to: '/otp', replace: true })
  }

  /**
   * Redirect to login page
   */
  const redirectToLogin = (redirectTo?: string) => {
    const safeRedirect = getSafeAuthRedirect(redirectTo)
    navigate({
      to: '/sign-in',
      replace: true,
      ...(safeRedirect ? { search: { redirect: safeRedirect } } : {}),
    })
  }

  /**
   * Redirect to register page
   */
  const redirectToRegister = (redirectTo?: string) => {
    const safeRedirect = getSafeAuthRedirect(redirectTo)
    navigate({
      to: '/sign-up',
      replace: true,
      ...(safeRedirect ? { search: { redirect: safeRedirect } } : {}),
    })
  }

  return {
    handleLoginSuccess,
    redirectTo2FA,
    redirectToLogin,
    redirectToRegister,
  }
}
