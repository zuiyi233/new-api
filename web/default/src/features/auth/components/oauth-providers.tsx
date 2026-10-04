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
import { useCallback, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import {
  IconDiscord,
  IconGithub,
  IconLinuxDo,
  IconWeChat,
} from '@/assets/brand-icons'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { telegramLogin } from '../api'
import { useAuthRedirect } from '../hooks/use-auth-redirect'
import { useOAuthLogin } from '../hooks/use-oauth-login'
import type { SystemStatus } from '../types'
import {
  TelegramLoginWidget,
  type TelegramAuthUser,
} from './telegram-login-widget'

type OAuthProvidersProps = {
  status: SystemStatus | null
  disabled?: boolean
  className?: string
  onWeChatLogin?: () => void
  isWeChatLoading?: boolean
  redirectTo?: string
}

type ProviderButton = {
  key: string
  label: string
  onClick: () => void
  icon?: ReactNode
  disabled?: boolean
}

function resolveTelegramBotName(status: SystemStatus | null): string {
  if (!status) return ''
  const fromRoot =
    typeof status.telegram_bot_name === 'string'
      ? status.telegram_bot_name
      : ''
  const fromData =
    typeof status.data?.telegram_bot_name === 'string'
      ? status.data.telegram_bot_name
      : ''
  return (fromRoot || fromData).trim()
}

export function OAuthProviders({
  status,
  disabled = false,
  className,
  onWeChatLogin,
  isWeChatLoading = false,
  redirectTo,
}: OAuthProvidersProps) {
  const { t } = useTranslation()
  const { handleLoginSuccess } = useAuthRedirect()
  const {
    isLoading,
    githubButtonText,
    githubButtonDisabled,
    handleGitHubLogin,
    handleDiscordLogin,
    handleOIDCLogin,
    handleLinuxDOLogin,
    handleCustomOAuthLogin,
  } = useOAuthLogin(status, redirectTo)

  const telegramBotName = resolveTelegramBotName(status)
  const showTelegram =
    Boolean(status?.telegram_oauth) && Boolean(telegramBotName)

  const handleTelegramAuth = useCallback(
    async (user: TelegramAuthUser) => {
      if (disabled || isLoading) {
        toast.error(t('Please agree to the legal terms first'))
        return
      }

      try {
        const fields = [
          'id',
          'first_name',
          'last_name',
          'username',
          'photo_url',
          'auth_date',
          'hash',
        ] as const
        const params: Record<string, string | number> = {}
        for (const field of fields) {
          const value = user[field]
          if (value !== undefined && value !== null && value !== '') {
            params[field] = value
          }
        }

        const res = await telegramLogin(params)
        if (res?.success) {
          await handleLoginSuccess(
            res.data as { id?: number } | null,
            redirectTo
          )
          toast.success(t('Signed in via Telegram'))
          return
        }
        toast.error(res?.message || t('Login failed'))
      } catch {
        toast.error(t('Failed to start Telegram login'))
      }
    },
    [disabled, handleLoginSuccess, isLoading, redirectTo, t]
  )

  const providerButtons: ProviderButton[] = []

  if (status?.wechat_login && onWeChatLogin) {
    providerButtons.push({
      key: 'wechat',
      label: t('Continue with WeChat'),
      onClick: onWeChatLogin,
      icon: <IconWeChat className='h-4 w-4' />,
      disabled: isWeChatLoading,
    })
  }

  if (status?.github_oauth) {
    providerButtons.push({
      key: 'github',
      label: githubButtonText || t('Continue with GitHub'),
      onClick: handleGitHubLogin,
      icon: <IconGithub className='h-4 w-4' />,
      disabled: githubButtonDisabled,
    })
  }

  if (status?.discord_oauth) {
    providerButtons.push({
      key: 'discord',
      label: t('Continue with Discord'),
      onClick: handleDiscordLogin,
      icon: <IconDiscord className='h-4 w-4' />,
    })
  }

  if (status?.oidc_enabled) {
    const oidcDisplayName = status.oidc_display_name?.trim() || 'OIDC'
    providerButtons.push({
      key: 'oidc',
      label: t('Continue with {{name}}', { name: oidcDisplayName }),
      onClick: handleOIDCLogin,
    })
  }

  if (status?.linuxdo_oauth) {
    providerButtons.push({
      key: 'linuxdo',
      label: t('Continue with LinuxDO'),
      onClick: handleLinuxDOLogin,
      icon: <IconLinuxDo className='h-4 w-4' />,
    })
  }

  // Custom OAuth providers
  const customProviders = status?.custom_oauth_providers
  if (customProviders && customProviders.length > 0) {
    for (const provider of customProviders) {
      providerButtons.push({
        key: `custom-${provider.slug}`,
        label: t('Continue with {{name}}', { name: provider.name }),
        onClick: () => handleCustomOAuthLogin(provider),
      })
    }
  }

  if (providerButtons.length === 0 && !showTelegram) return null

  return (
    <div className={cn('space-y-3', className)}>
      <div className='relative'>
        <div className='absolute inset-0 flex items-center'>
          <span className='w-full border-t' />
        </div>
        <div className='relative flex justify-center text-xs uppercase'>
          <span className='bg-background text-muted-foreground px-2'>
            {t('Or continue with')}
          </span>
        </div>
      </div>

      <div className='flex flex-col gap-2'>
        {providerButtons.map(
          ({ key, label, onClick, icon, disabled: extraDisabled }) => (
            <Button
              key={key}
              variant='outline'
              type='button'
              disabled={disabled || isLoading || extraDisabled}
              onClick={onClick}
              className='h-11 w-full justify-center gap-2 rounded-lg'
            >
              {icon}
              {label}
            </Button>
          )
        )}

        {showTelegram ? (
          <TelegramLoginWidget
            botName={telegramBotName}
            onAuth={handleTelegramAuth}
            disabled={disabled || isLoading}
          />
        ) : null}
      </div>
    </div>
  )
}
