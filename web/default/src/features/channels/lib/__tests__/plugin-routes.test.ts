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
import { describe, expect, test } from 'vitest'
import { CHANNEL_TYPE_TASK_PLUGIN } from '../../constants'
import { channelSchema, type ChannelPluginRelayRoute } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  type ChannelFormValues,
} from '../channel-form'
import {
  isPluginRelayRouteOn,
  pluginRelayRouteKey,
  readPluginRouteToggles,
  servedPluginRelayRoutes,
  servesNoPluginRelayRoute,
  setPluginRelayRouteToggle,
} from '../channel-plugin-routes'

const CHAT_ROUTE: ChannelPluginRelayRoute = {
  key: '/v1/chat/completions|gpt-5',
  incoming_path: '/v1/chat/completions',
  upstream_path: '/v1/messages',
  converter: 'plugin',
  models: ['gpt-5'],
  default_enabled: true,
}

const VIDEO_ROUTE: ChannelPluginRelayRoute = {
  key: '/v1/videos',
  incoming_path: '/v1/videos',
  default_enabled: false,
}

function pluginChannelForm(
  overrides: Partial<ChannelFormValues> = {}
): ChannelFormValues {
  return {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Video plugin',
    type: CHANNEL_TYPE_TASK_PLUGIN,
    base_url: 'https://api.example.com',
    key: 'plugin-key',
    models: 'gpt-5',
    task_plugin_key: 'video',
    ...overrides,
  }
}

function savedOtherSettings(form: ChannelFormValues): Record<string, unknown> {
  const payload = transformFormDataToCreatePayload(
    channelFormSchema.parse(form)
  )
  return JSON.parse(payload.channel.settings ?? '{}')
}

function savedChannelSetting(form: ChannelFormValues): Record<string, unknown> {
  const payload = transformFormDataToCreatePayload(
    channelFormSchema.parse(form)
  )
  return JSON.parse(payload.channel.setting ?? '{}')
}

describe('plugin relay route keys', () => {
  test('keys a route by its incoming path and models', () => {
    expect(pluginRelayRouteKey(CHAT_ROUTE)).toBe('/v1/chat/completions|gpt-5')
    expect(pluginRelayRouteKey(VIDEO_ROUTE)).toBe('/v1/videos')
  })

  test('builds the same key when the server sent none', () => {
    expect(
      pluginRelayRouteKey({
        incoming_path: ' /v1/responses ',
        models: [' gpt-5 ', 'gpt-5-mini', ''],
      })
    ).toBe('/v1/responses|gpt-5,gpt-5-mini')
  })
})

describe('plugin relay route defaults', () => {
  test('serves a route unless the plugin declares it off', () => {
    expect(isPluginRelayRouteOn(CHAT_ROUTE, undefined)).toBe(true)
    expect(isPluginRelayRouteOn(VIDEO_ROUTE, undefined)).toBe(false)
    expect(isPluginRelayRouteOn({ incoming_path: '/v1/models' }, {})).toBe(true)
  })

  test('a stored toggle overrides the declared default', () => {
    expect(isPluginRelayRouteOn(CHAT_ROUTE, { [CHAT_ROUTE.key!]: false })).toBe(
      false
    )
    expect(
      isPluginRelayRouteOn(VIDEO_ROUTE, { [VIDEO_ROUTE.key!]: true })
    ).toBe(true)
  })

  test('keeps only stored entries that differ from the default', () => {
    expect(
      readPluginRouteToggles([CHAT_ROUTE, VIDEO_ROUTE], {
        '/v1/chat/completions|gpt-5': true,
        '/v1/videos': true,
        '/v1/removed': false,
        '/v1/responses': 'on',
      })
    ).toEqual({ '/v1/videos': true })
    expect(readPluginRouteToggles([CHAT_ROUTE], null)).toEqual({})
  })

  test('writes a deviation and drops the entry at the default', () => {
    expect(setPluginRelayRouteToggle(CHAT_ROUTE, undefined, false)).toEqual({
      '/v1/chat/completions|gpt-5': false,
    })
    expect(
      setPluginRelayRouteToggle(
        CHAT_ROUTE,
        { '/v1/chat/completions|gpt-5': false },
        true
      )
    ).toEqual({})
    expect(setPluginRelayRouteToggle(VIDEO_ROUTE, undefined, true)).toEqual({
      '/v1/videos': true,
    })
    expect(
      setPluginRelayRouteToggle(VIDEO_ROUTE, { '/v1/videos': true }, false)
    ).toEqual({})
  })
})

describe('served plugin routes', () => {
  test('lists the served routes in the declared order', () => {
    expect(
      servedPluginRelayRoutes([CHAT_ROUTE, VIDEO_ROUTE], undefined).map(
        (route) => route.incoming_path
      )
    ).toEqual(['/v1/chat/completions'])
    expect(
      servedPluginRelayRoutes([CHAT_ROUTE, VIDEO_ROUTE], {
        '/v1/chat/completions|gpt-5': false,
        '/v1/videos': true,
      }).map((route) => route.incoming_path)
    ).toEqual(['/v1/videos'])
  })

  test('reports a channel that serves nothing', () => {
    expect(servesNoPluginRelayRoute([], undefined)).toBe(false)
    expect(servesNoPluginRelayRoute([CHAT_ROUTE], undefined)).toBe(false)
    expect(
      servesNoPluginRelayRoute([CHAT_ROUTE, VIDEO_ROUTE], {
        '/v1/chat/completions|gpt-5': false,
      })
    ).toBe(true)
  })
})

describe('plugin routes in the channel form', () => {
  test('saves the plugin key and the switched-off routes', () => {
    const form = pluginChannelForm({
      plugin_routes: { '/v1/chat/completions|gpt-5': false },
    })

    expect(savedChannelSetting(form)).toMatchObject({
      task_plugin_key: 'video',
    })
    expect(savedOtherSettings(form)).toMatchObject({
      plugin_routes: { '/v1/chat/completions|gpt-5': false },
    })
  })

  test('leaves plugin_routes out when every route keeps its default', () => {
    expect(savedOtherSettings(pluginChannelForm())).not.toHaveProperty(
      'plugin_routes'
    )
  })

  test('keeps plugin settings off other channel types', () => {
    const form = pluginChannelForm({ type: 1, models: 'gpt-4o' })

    expect(savedChannelSetting(form)).not.toHaveProperty('task_plugin_key')
    expect(savedOtherSettings(form)).not.toHaveProperty('plugin_routes')
  })

  test('reads the saved plugin key and toggles back into the form', () => {
    const payload = transformFormDataToCreatePayload(
      channelFormSchema.parse(
        pluginChannelForm({
          plugin_routes: { '/v1/chat/completions|gpt-5': false },
        })
      )
    ).channel
    const defaults = transformChannelToFormDefaults(
      channelSchema.parse({
        ...payload,
        other: '',
        remark: '',
        id: 9,
        status: 1,
        created_time: 1,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
      })
    )

    expect(defaults.task_plugin_key).toBe('video')
    expect(defaults.plugin_routes).toEqual({
      '/v1/chat/completions|gpt-5': false,
    })
    expect(
      readPluginRouteToggles([CHAT_ROUTE], defaults.plugin_routes)
    ).toEqual({ '/v1/chat/completions|gpt-5': false })
  })
})

describe('plugin config in the channel form', () => {
  test('saves the config the plugin schema declares', () => {
    const form = pluginChannelForm({
      plugin_config: { region: 'eu', uploadBase: 'https://up.example/v1' },
    })

    expect(savedOtherSettings(form)).toMatchObject({
      plugin_config: { region: 'eu', uploadBase: 'https://up.example/v1' },
    })
  })

  test('leaves plugin_config out when the plugin declares no config', () => {
    expect(savedOtherSettings(pluginChannelForm())).not.toHaveProperty(
      'plugin_config'
    )
  })

  test('keeps plugin config off other channel types', () => {
    const form = pluginChannelForm({
      type: 1,
      models: 'gpt-4o',
      plugin_config: { region: 'eu' },
    })

    expect(savedOtherSettings(form)).not.toHaveProperty('plugin_config')
  })

  test('reads the saved plugin config back into the form', () => {
    const payload = transformFormDataToCreatePayload(
      channelFormSchema.parse(
        pluginChannelForm({ plugin_config: { region: 'eu' } })
      )
    ).channel
    const defaults = transformChannelToFormDefaults(
      channelSchema.parse({
        ...payload,
        other: '',
        remark: '',
        id: 9,
        status: 1,
        created_time: 1,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
      })
    )

    expect(defaults.plugin_config).toEqual({ region: 'eu' })
  })
})
