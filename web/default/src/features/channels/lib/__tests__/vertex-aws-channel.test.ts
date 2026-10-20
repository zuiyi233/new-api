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
// LOCAL-ADAPT: upstream a0bf6a8a4 + d03220473 — Vertex api_key 模式的 project
// 与 AWS 接口选择在表单保存/回填/切换服务商时的持久化契约。
import { describe, expect, test } from 'vitest'
import { channelSchema } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  type ChannelFormValues,
} from '../channel-form'

const CHANNEL_TYPE_VERTEX_AI = 41
const CHANNEL_TYPE_AWS = 33
const CHANNEL_TYPE_CLAUDE = 14

function savedSettings(form: ChannelFormValues): Record<string, unknown> {
  const payload = transformFormDataToCreatePayload(
    channelFormSchema.parse(form)
  )
  return JSON.parse(payload.channel.settings ?? '{}')
}

function vertexAPIKeyForm(
  overrides: Partial<ChannelFormValues> = {}
): ChannelFormValues {
  return {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Vertex AI',
    type: CHANNEL_TYPE_VERTEX_AI,
    key: 'test-key',
    models: 'gemini-4-argon',
    other: '{"default":"global"}',
    vertex_key_type: 'api_key',
    ...overrides,
  }
}

describe('Vertex AI API Key project ID', () => {
  test('saves the trimmed project ID in API Key mode', () => {
    const settings = savedSettings(
      vertexAPIKeyForm({ vertex_project_id: ' my-project ' })
    )

    expect(settings).toMatchObject({
      vertex_key_type: 'api_key',
      vertex_project_id: 'my-project',
    })
  })

  test('accepts API Key mode without a project ID and saves none', () => {
    const form = vertexAPIKeyForm({ vertex_project_id: '  ' })

    expect(channelFormSchema.safeParse(form).success).toBe(true)
    expect(savedSettings(form)).not.toHaveProperty('vertex_project_id')
  })

  test('drops a saved project ID after switching to JSON keys', () => {
    const settings = savedSettings(
      vertexAPIKeyForm({
        vertex_key_type: 'json',
        key: '{"project_id":"json-project"}',
        vertex_project_id: 'my-project',
        settings: JSON.stringify({
          vertex_key_type: 'api_key',
          vertex_project_id: 'my-project',
        }),
      })
    )

    expect(settings).toMatchObject({ vertex_key_type: 'json' })
    expect(settings).not.toHaveProperty('vertex_project_id')
  })

  test('loads the saved project ID when editing a channel', () => {
    const channel = channelSchema.parse({
      id: 7,
      name: 'Vertex AI',
      type: CHANNEL_TYPE_VERTEX_AI,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      models: 'gemini-4-argon',
      group: 'default',
      other: '{"default":"global"}',
      settings: JSON.stringify({
        vertex_key_type: 'api_key',
        vertex_project_id: 'my-project',
      }),
    })

    expect(transformChannelToFormDefaults(channel).vertex_project_id).toBe(
      'my-project'
    )
  })
})

describe('AWS API interface selection', () => {
  test.each(['invoke_model', 'mantle'] as const)(
    'round-trips the %s interface without losing other settings',
    (apiType) => {
      const form = channelFormSchema.parse({
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'AWS',
        type: CHANNEL_TYPE_AWS,
        key: 'key|us-east-1',
        models: 'claude-opus-4-7',
        aws_api_type: apiType,
        aws_key_type: 'api_key',
        settings: '{"custom_option":true}',
      })
      const payload = transformFormDataToCreatePayload(form).channel
      expect(JSON.parse(payload.settings ?? '{}')).toMatchObject({
        aws_api_type: apiType,
        aws_key_type: 'api_key',
        custom_option: true,
      })
      const channel = channelSchema.parse({
        ...payload,
        other: '',
        remark: '',
        id: 7,
        status: 1,
        created_time: 1,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
      })
      expect(transformChannelToFormDefaults(channel).aws_api_type).toBe(apiType)
    }
  )

  test('changing an AWS channel to another provider removes the AWS interface setting', () => {
    const form = channelFormSchema.parse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'Claude',
      type: CHANNEL_TYPE_CLAUDE,
      key: 'test-key',
      models: 'claude-opus-4-7',
      aws_api_type: 'mantle',
      settings: '{"aws_api_type":"mantle","aws_key_type":"api_key"}',
    })
    const settings = JSON.parse(
      transformFormDataToCreatePayload(form).channel.settings ?? '{}'
    )
    expect(settings).not.toHaveProperty('aws_api_type')
    expect(settings).not.toHaveProperty('aws_key_type')
  })
})
