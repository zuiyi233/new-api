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
import type { UseFormReturn } from 'react-hook-form'
import { Search } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { isAbsoluteHttpUrl } from '@/lib/oauth'
import { Button } from '@/components/ui/button'
import { useDiscoverEndpoints } from '../hooks/use-custom-oauth-mutations'
import type { CustomOAuthFormValues } from '../types'

type DiscoveryButtonProps = {
  form: UseFormReturn<CustomOAuthFormValues>
}

export function DiscoveryButton(props: DiscoveryButtonProps) {
  const { t } = useTranslation()
  const discover = useDiscoverEndpoints()

  const handleDiscover = async () => {
    const wellKnown = props.form.getValues('well_known')
    if (!wellKnown) {
      toast.error(t('Please enter a Well-Known URL first'))
      return
    }

    if (!isAbsoluteHttpUrl(wellKnown)) {
      toast.error(t('Well-Known URL must start with http:// or https://'))
      return
    }

    const res = await discover.mutateAsync(wellKnown)
    if (res.success && res.data?.discovery) {
      const disc = res.data.discovery
      const discoveredEndpoints = [
        [
          'authorization_endpoint',
          'Authorization endpoint',
          disc.authorization_endpoint,
        ],
        ['token_endpoint', 'Token endpoint', disc.token_endpoint],
        ['user_info_endpoint', 'User info endpoint', disc.userinfo_endpoint],
      ] as const
      for (const [field, label, endpoint] of discoveredEndpoints) {
        if (!endpoint) continue
        if (!isAbsoluteHttpUrl(endpoint)) {
          toast.error(
            t('Discovery returned an invalid OAuth endpoint', {
              endpoint: label,
            })
          )
          return
        }
        props.form.setValue(field, endpoint, { shouldDirty: true })
      }
      if (disc.scopes_supported && disc.scopes_supported.length > 0) {
        const currentScopes = props.form.getValues('scopes')
        if (!currentScopes) {
          const defaultScopes = disc.scopes_supported
            .filter((s) => ['openid', 'profile', 'email'].includes(s))
            .join(' ')
          if (defaultScopes) {
            props.form.setValue('scopes', defaultScopes, {
              shouldDirty: true,
            })
          }
        }
      }
    }
  }

  return (
    <Button
      type='button'
      variant='outline'
      size='sm'
      onClick={handleDiscover}
      disabled={discover.isPending}
    >
      <Search className='mr-1.5 h-3.5 w-3.5' />
      {discover.isPending ? t('Discovering...') : t('Auto-discover')}
    </Button>
  )
}
