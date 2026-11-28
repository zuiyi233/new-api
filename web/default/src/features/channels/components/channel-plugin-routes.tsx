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
import { TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import {
  type PluginRouteToggles,
  isPluginRelayRouteOn,
  pluginRelayRouteModels,
  servedPluginRelayRoutes,
  servesNoPluginRelayRoute,
  setPluginRelayRouteToggle,
} from '../lib/channel-plugin-routes'
import type { ChannelPluginRelayRoute } from '../types'

function RouteModels(props: { route: ChannelPluginRelayRoute }) {
  const { t } = useTranslation()
  const models = pluginRelayRouteModels(props.route)
  if (models.length === 0) {
    return <Badge variant='secondary'>{t('All models')}</Badge>
  }
  return (
    <>
      {models.map((model) => (
        <Badge key={model} variant='outline' className='font-mono'>
          {model}
        </Badge>
      ))}
    </>
  )
}

function RouteDestination(props: { route: ChannelPluginRelayRoute }) {
  const { t } = useTranslation()
  const upstream = props.route.upstream_path?.trim()
  const converter = props.route.converter?.trim()
  if (!upstream && !converter) return null
  return (
    <p className='text-muted-foreground truncate font-mono text-xs'>
      {upstream
        ? t('Upstream: {{path}}', { path: upstream })
        : t('Upstream path as requested')}
      {converter ? ` · ${t('Converter: {{converter}}', { converter })}` : ''}
    </p>
  )
}

/**
 * The routes a channel serves right now, read-only: the incoming path, the
 * models the route accepts, and its state.
 */
export function ChannelPluginRoutesView(props: {
  routes: readonly ChannelPluginRelayRoute[]
  toggles: PluginRouteToggles | undefined
}) {
  const { t } = useTranslation()
  const served = servedPluginRelayRoutes(props.routes, props.toggles)

  if (served.length === 0) {
    return (
      <p className='text-destructive text-xs'>
        {t('This channel serves no plugin route.')}
      </p>
    )
  }

  return (
    <ul className='flex flex-col gap-1.5'>
      {served.map((route) => (
        <li
          key={route.key ?? route.incoming_path}
          className='flex flex-wrap items-center gap-1.5'
        >
          <Badge variant='outline'>{t('Served')}</Badge>
          <code className='font-mono text-xs break-all'>
            {route.incoming_path}
          </code>
          <RouteModels route={route} />
        </li>
      ))}
    </ul>
  )
}

type ChannelPluginRoutesProps = {
  routes: readonly ChannelPluginRelayRoute[]
  toggles: PluginRouteToggles
  onChange: (toggles: PluginRouteToggles) => void
  disabled?: boolean
  /**
   * What the saved channel serves. Present while editing, so an administrator
   * sees the live behaviour beside the edits not saved yet.
   */
  savedToggles?: PluginRouteToggles
}

/**
 * Switches a task plugin channel's relay routes on and off. A route keeps the
 * plugin's declared default until it is changed; a channel that serves no
 * route answers nothing, which the card says outright.
 */
export function ChannelPluginRoutes(props: ChannelPluginRoutesProps) {
  const { t } = useTranslation()
  const servesNothing = servesNoPluginRelayRoute(props.routes, props.toggles)

  return (
    <div className='flex flex-col gap-3'>
      <div className='divide-border border-border/60 divide-y border-y'>
        {props.routes.map((route) => (
          <div
            key={route.key ?? route.incoming_path}
            className='flex flex-col gap-2 px-3 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4'
          >
            <div className='flex min-w-0 flex-col gap-1'>
              <div className='flex flex-wrap items-center gap-1.5'>
                <code className='text-foreground font-mono text-xs break-all'>
                  {route.incoming_path}
                </code>
                <RouteModels route={route} />
              </div>
              <RouteDestination route={route} />
            </div>
            <Switch
              checked={isPluginRelayRouteOn(route, props.toggles)}
              disabled={props.disabled}
              aria-label={t('Serve {{path}}', { path: route.incoming_path })}
              onCheckedChange={(checked) =>
                props.onChange(
                  setPluginRelayRouteToggle(route, props.toggles, checked)
                )
              }
            />
          </div>
        ))}
      </div>

      {servesNothing && (
        <Alert variant='destructive'>
          <TriangleAlert aria-hidden='true' />
          <AlertTitle>{t('This channel will serve no route')}</AlertTitle>
          <AlertDescription>
            {t(
              'Every route of the plugin is switched off, so requests sent to this channel fail.'
            )}
          </AlertDescription>
        </Alert>
      )}

      {props.savedToggles && (
        <div className='flex flex-col gap-1.5'>
          <span className='text-muted-foreground text-xs font-medium'>
            {t('Served now, as saved')}
          </span>
          <ChannelPluginRoutesView
            routes={props.routes}
            toggles={props.savedToggles}
          />
        </div>
      )}
    </div>
  )
}
