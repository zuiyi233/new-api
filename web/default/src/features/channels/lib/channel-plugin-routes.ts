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
import type { ChannelPluginRelayRoute } from '../types'

export type PluginRouteToggles = Record<string, boolean>

/**
 * Names a relay route the way the server keys `other_settings.plugin_routes`:
 * its incoming path, plus "|" and its models joined with "," when it lists
 * models. The option endpoint sends the key already; a route without one is
 * keyed the same way here so an older server still lines up.
 */
export function pluginRelayRouteKey(route: ChannelPluginRelayRoute): string {
  const key = route.key?.trim()
  if (key) return key
  const path = String(route.incoming_path || '').trim()
  const models = (route.models ?? [])
    .map((model) => String(model).trim())
    .filter(Boolean)
  return models.length > 0 ? `${path}|${models.join(',')}` : path
}

/** Whether a channel that never touched this route serves it. */
export function isPluginRelayRouteDefaultOn(
  route: ChannelPluginRelayRoute
): boolean {
  return route.default_enabled !== false
}

/** Whether the channel serves a route, given the toggles it stored. */
export function isPluginRelayRouteOn(
  route: ChannelPluginRelayRoute,
  toggles: PluginRouteToggles | undefined
): boolean {
  const stored = toggles?.[pluginRelayRouteKey(route)]
  return typeof stored === 'boolean'
    ? stored
    : isPluginRelayRouteDefaultOn(route)
}

/**
 * Reads what a channel serves as the toggles a channel stores: only the
 * routes the form knows whose stored value differs from their default.
 */
export function readPluginRouteToggles(
  routes: readonly ChannelPluginRelayRoute[],
  stored: unknown
): PluginRouteToggles {
  const toggles: PluginRouteToggles = {}
  if (!stored || typeof stored !== 'object' || Array.isArray(stored)) {
    return toggles
  }
  const record = stored as Record<string, unknown>
  for (const route of routes) {
    const key = pluginRelayRouteKey(route)
    const value = record[key]
    if (
      typeof value === 'boolean' &&
      value !== isPluginRelayRouteDefaultOn(route)
    ) {
      toggles[key] = value
    }
  }
  return toggles
}

/**
 * Sets one route the way a channel stores it: a route switched back to its
 * default leaves no entry, so an untouched channel keeps an empty map.
 */
export function setPluginRelayRouteToggle(
  route: ChannelPluginRelayRoute,
  toggles: PluginRouteToggles | undefined,
  on: boolean
): PluginRouteToggles {
  const next: PluginRouteToggles = { ...(toggles ?? {}) }
  const key = pluginRelayRouteKey(route)
  if (on === isPluginRelayRouteDefaultOn(route)) {
    delete next[key]
  } else {
    next[key] = on
  }
  return next
}

/** The routes the channel serves, in the plugin's declared order. */
export function servedPluginRelayRoutes(
  routes: readonly ChannelPluginRelayRoute[],
  toggles: PluginRouteToggles | undefined
): ChannelPluginRelayRoute[] {
  return routes.filter((route) => isPluginRelayRouteOn(route, toggles))
}

/**
 * Whether the plugin declares routes and the channel serves none of them: the
 * channel answers no request at all.
 */
export function servesNoPluginRelayRoute(
  routes: readonly ChannelPluginRelayRoute[],
  toggles: PluginRouteToggles | undefined
): boolean {
  return (
    routes.length > 0 && servedPluginRelayRoutes(routes, toggles).length === 0
  )
}

/** The model list a route accepts, or an empty list when it accepts any. */
export function pluginRelayRouteModels(
  route: ChannelPluginRelayRoute
): string[] {
  return (route.models ?? [])
    .map((model) => String(model).trim())
    .filter(Boolean)
}
