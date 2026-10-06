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
import { useEffect } from 'react'
import type { AxiosRequestConfig } from 'axios'
import {
  createFileRoute,
  useNavigate,
  useParams,
  useSearch,
} from '@tanstack/react-router'
import i18next from 'i18next'
import { toast } from 'sonner'
import { useAuthStore } from '@/stores/auth-store'
import { api, getSelf } from '@/lib/api'
import { OAuthCallbackScreen } from '@/features/auth/components/oauth-callback-screen'
import { OAUTH_BIND_STORAGE_KEY } from '@/features/auth/constants'
import {
  getOAuthSessionStorage,
  resolveOAuthCallbackMode,
} from '@/features/auth/lib/oauth-callback-mode'
import {
  getOAuthLoginBundle,
  getOAuthLoginUser,
  getOAuthRedirectPath,
  isOAuthBindResponse,
  parseOAuthCallbackResponse,
} from '@/features/auth/lib/oauth-callback-response'
import {
  getSafeAuthRedirect,
  isServerHandledRedirect,
} from '@/features/auth/lib/redirect'

type OAuthRequestConfig = AxiosRequestConfig & {
  skipBusinessError?: boolean
}

function OAuthCallback() {
  const navigate = useNavigate()
  const { provider } = useParams({ from: '/oauth/$provider' }) as {
    provider: string
  }
  const search = useSearch({ from: '/oauth/$provider' }) as {
    code?: string
    state?: string
    redirect?: string
  }
  const callbackState = search.state ?? ''
  const mode: 'login' | 'bind' =
    typeof window === 'undefined'
      ? 'login'
      : resolveOAuthCallbackMode(provider, callbackState, {
          opener: window.opener,
          storage: getOAuthSessionStorage(window),
        })

  useEffect(() => {
    ;(async () => {
      const safeNavigate = (target: string) => {
        if (isServerHandledRedirect(target)) {
          window.location.replace(target)
          return
        }
        navigate({ to: target as never, replace: true })
        if (typeof window !== 'undefined') {
          setTimeout(() => {
            const normalizedTarget = target.startsWith('/')
              ? target
              : `/${target}`
            const currentPath =
              window.location.pathname + window.location.search
            if (
              currentPath !== normalizedTarget &&
              currentPath !== `${normalizedTarget}/`
            ) {
              window.location.replace(target)
            }
          }, 100)
        }
      }

      const isBindingFlow = mode === 'bind'
      const notifyBindingResult = (
        status: 'success' | 'error',
        message?: string
      ) => {
        if (typeof window === 'undefined') return
        try {
          window.localStorage.setItem(
            OAUTH_BIND_STORAGE_KEY,
            JSON.stringify({
              provider,
              status,
              timestamp: Date.now(),
              ...(message ? { message } : {}),
            })
          )
        } catch (_error) {
          // ignore storage write failures
          void _error
        }
      }

      const closeBindingWindow = () => {
        if (typeof window === 'undefined') return
        try {
          window.close()
        } catch (_error) {
          void _error
        }
        setTimeout(() => {
          if (!window.closed) {
            window.location.replace('/profile/')
          }
        }, 200)
      }

      const handleBindingFailure = (message: string) => {
        notifyBindingResult('error', message)
        toast.error(message)
        closeBindingWindow()
      }

      if (!search?.code) {
        const message = i18next.t('Missing code')
        if (isBindingFlow) {
          handleBindingFailure(message)
        } else {
          toast.error(message)
          safeNavigate('/sign-in')
        }
        return
      }

      const finalizeLogin = async (): Promise<boolean> => {
        try {
          const selfResponse = await getSelf()
          const selfUser = getOAuthLoginUser(selfResponse)
          if (selfUser) {
            useAuthStore.getState().auth.setUser(selfUser)
            try {
              if (typeof window !== 'undefined' && selfUser.id != null) {
                window.localStorage.setItem('uid', String(selfUser.id))
              }
            } catch (_error) {
              void _error
            }
            return true
          }
        } catch (_error) {
          void _error
        }
        return false
      }

      const redirectAfterLogin = (target?: string) => {
        const to =
          getSafeAuthRedirect(target ?? search?.redirect) ?? '/dashboard'
        safeNavigate(to)
        toast.success(i18next.t('Signed in successfully!'))
      }

      const handleLoginFailure = async (message: string) => {
        if (await finalizeLogin()) {
          redirectAfterLogin()
          return
        }
        toast.error(message)
        safeNavigate('/sign-in')
      }

      try {
        const config: OAuthRequestConfig = {
          params: { code: search.code, state: callbackState },
          skipBusinessError: true,
        }
        const res = await api.get(`/api/oauth/${provider}`, config)
        const response = parseOAuthCallbackResponse(res?.data)
        const redirectPath = getOAuthRedirectPath(response)
        const loginUser = getOAuthLoginUser(response)
        if (response?.success === true) {
          const loginBundle = getOAuthLoginBundle(response)
          if (isOAuthBindResponse(response)) {
            toast.success(i18next.t('Binding successful!'))
            notifyBindingResult('success')
            if (isBindingFlow) {
              // Close the callback window if we opened a new tab for binding
              closeBindingWindow()
            } else {
              window.location.replace('/profile/')
            }
            return
          }
          // rc.41+ login responses carry the full session bundle; apply it
          // directly so the access token is available immediately.
          if (loginBundle) {
            useAuthStore.getState().auth.setBundle(loginBundle)
            try {
              if (typeof window !== 'undefined' && loginBundle.user.id != null) {
                window.localStorage.setItem(
                  'uid',
                  String(loginBundle.user.id)
                )
              }
            } catch (_error) {
              void _error
            }
            redirectAfterLogin(getOAuthRedirectPath(response))
            return
          }
          // Otherwise it's a login, use payload user if available
          if (loginUser) {
            useAuthStore.getState().auth.setUser(loginUser)
            try {
              if (typeof window !== 'undefined' && loginUser.id != null) {
                window.localStorage.setItem('uid', String(loginUser.id))
              }
            } catch (_error) {
              void _error
            }
            redirectAfterLogin(getOAuthRedirectPath(response))
            return
          }
          if (await finalizeLogin()) {
            redirectAfterLogin(redirectPath)
            return
          }
          toast.error(response.message || i18next.t('OAuth failed'))
          safeNavigate('/sign-in')
          return
        }
        const message = response?.message || 'OAuth failed'
        if (response?.success === false && !isBindingFlow) {
          // When logging in with an already bound GitHub account, backend may return this message
          if (message === '该 GitHub 账户已被绑定') {
            if (await finalizeLogin()) {
              redirectAfterLogin()
              return
            }
          }
        }
        if (isBindingFlow) {
          handleBindingFailure(message)
        } else {
          await handleLoginFailure(message)
        }
        return
      } catch (error) {
        const errorResponseData =
          error &&
          typeof error === 'object' &&
          'response' in error &&
          (error as { response?: { data?: unknown } }).response?.data
        const response = parseOAuthCallbackResponse(errorResponseData)
        const message =
          response?.message ??
          (error instanceof Error ? error.message : undefined) ??
          'OAuth failed'

        if (isBindingFlow) {
          handleBindingFailure(message)
          return
        }
        await handleLoginFailure(message)
        return
      }
    })()
  }, [callbackState, mode, navigate, provider, search])

  return <OAuthCallbackScreen provider={provider} mode={mode} />
}

export const Route = createFileRoute('/oauth/$provider')({
  component: OAuthCallback,
})
