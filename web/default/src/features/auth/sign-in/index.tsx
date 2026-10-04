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
import { Link, useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useStatus } from '@/hooks/use-status'
import { AuthLayout } from '../auth-layout'
import { getSafeAuthRedirect } from '../lib/redirect'
import { UserAuthForm } from './components/user-auth-form'

export function SignIn() {
  const { t } = useTranslation()
  const { redirect } = useSearch({ from: '/(auth)/sign-in' })
  const safeRedirect = getSafeAuthRedirect(redirect)
  const { status } = useStatus()
  const registerEnabled =
    status?.register_enabled ?? status?.data?.register_enabled ?? true
  const passwordRegisterEnabled =
    status?.password_register_enabled ??
    status?.data?.password_register_enabled ??
    true
  const telegramBotName =
    (typeof status?.telegram_bot_name === 'string' &&
      status.telegram_bot_name.trim()) ||
    (typeof status?.data?.telegram_bot_name === 'string' &&
      status.data.telegram_bot_name.trim()) ||
    ''
  const hasOAuthRegistration =
    Boolean(status?.wechat_login) ||
    Boolean(status?.github_oauth) ||
    Boolean(status?.discord_oauth) ||
    Boolean(status?.oidc_enabled) ||
    Boolean(status?.linuxdo_oauth) ||
    (Boolean(status?.telegram_oauth) && Boolean(telegramBotName)) ||
    Boolean(status?.custom_oauth_providers?.length)
  const canRegister =
    registerEnabled && (passwordRegisterEnabled || hasOAuthRegistration)

  return (
    <AuthLayout>
      <div className='w-full space-y-8'>
        <div className='space-y-2'>
          <h2 className='text-center text-2xl font-semibold tracking-tight sm:text-left'>
            {t('Sign in')}
          </h2>
          {canRegister && (
            <p className='text-muted-foreground text-left text-sm sm:text-base'>
              {t("Don't have an account?")}{' '}
              <Link
                to='/sign-up'
                search={safeRedirect ? { redirect: safeRedirect } : {}}
                className='hover:text-primary font-medium underline underline-offset-4'
              >
                {t('Sign up')}
              </Link>
              .
            </p>
          )}
        </div>

        <UserAuthForm redirectTo={safeRedirect} />
      </div>
    </AuthLayout>
  )
}
