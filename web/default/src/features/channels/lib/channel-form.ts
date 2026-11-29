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
import { z } from 'zod'
import {
  CHANNEL_STATUS,
  CHANNEL_TYPE_NEW_API,
  CHANNEL_TYPE_TASK_PLUGIN,
  ERROR_MESSAGES,
  MODEL_FETCHABLE_TYPES,
} from '../constants'
import type { Channel } from '../types'
import {
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  advancedCustomConfigUsesRelativeUpstreamPath,
  hasValidAdvancedCustomModelListRoute,
  parseAdvancedCustomConfig,
  stringifyAdvancedCustomConfig,
  validateAdvancedCustomConfig,
} from './advanced-custom'

// ============================================================================
// HTTP Transport Controls (stored in channel setting JSON)
// ============================================================================

export const HTTP_PROTOCOL_AUTO = 'auto'
export const HTTP_PROTOCOL_HTTP1 = 'http1'
export const MAX_HTTP2_CONNECTION_SHARDS = 8

/**
 * Normalize a stored http_protocol value to a valid form value.
 * Unknown or empty values fall back to auto.
 */
export function normalizeHttpProtocol(value: unknown): 'auto' | 'http1' {
  return value === HTTP_PROTOCOL_HTTP1
    ? HTTP_PROTOCOL_HTTP1
    : HTTP_PROTOCOL_AUTO
}

/**
 * Normalize a stored http2_connection_shards value, clamped to 1..8.
 * Zero/unset means 1.
 */
export function normalizeHttp2ConnectionShards(value: unknown): number {
  const shards = Math.round(Number(value))
  if (!Number.isFinite(shards)) return 1
  if (shards < 1) return 1
  if (shards > MAX_HTTP2_CONNECTION_SHARDS) return MAX_HTTP2_CONNECTION_SHARDS
  return shards
}

export interface ScheduleWindowValue {
  days: number[]
  start: string
  end: string
}

/**
 * Normalize stored availability windows into editable values. Entries that are
 * not objects are dropped; a missing day list means "every day".
 */
export function normalizeScheduleWindows(
  value: unknown
): ScheduleWindowValue[] {
  if (!Array.isArray(value)) return []
  const windows: ScheduleWindowValue[] = []
  for (const entry of value) {
    if (typeof entry !== 'object' || entry === null) continue
    const record = entry as Record<string, unknown>
    windows.push({
      days: Array.isArray(record.days)
        ? record.days.filter(
            (day): day is number =>
              typeof day === 'number' &&
              Number.isInteger(day) &&
              day >= 0 &&
              day <= 6
          )
        : [],
      start:
        typeof record.start === 'string' && record.start !== ''
          ? record.start
          : '00:00',
      end:
        typeof record.end === 'string' && record.end !== ''
          ? record.end
          : '23:59',
    })
  }
  return windows
}

// ============================================================================
// Form Validation Schema
// ============================================================================

function parseOptionalJson(value: string | undefined): unknown {
  if (!value?.trim()) return undefined
  return JSON.parse(value)
}

function isJsonObjectValue(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isOptionalJsonObject(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    return parsed === undefined || isJsonObjectValue(parsed)
  } catch {
    return false
  }
}

function isOptionalModelMapping(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (!isJsonObjectValue(parsed)) return false
    return Object.values(parsed).every((item) => typeof item === 'string')
  } catch {
    return false
  }
}

function isOptionalStatusCodeMapping(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (!isJsonObjectValue(parsed)) return false
    return Object.entries(parsed).every(([from, to]) => {
      const fromCode = Number(from)
      const toCode = Number(to)
      return (
        Number.isInteger(fromCode) &&
        Number.isInteger(toCode) &&
        fromCode >= 100 &&
        fromCode <= 599 &&
        toCode >= 100 &&
        toCode <= 599
      )
    })
  } catch {
    return false
  }
}

function isCodexCredential(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    return (
      isJsonObjectValue(parsed) &&
      typeof parsed.access_token === 'string' &&
      parsed.access_token.trim().length > 0 &&
      typeof parsed.account_id === 'string' &&
      parsed.account_id.trim().length > 0
    )
  } catch {
    return false
  }
}

function isVertexJsonKey(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (Array.isArray(parsed)) {
      return parsed.every((item) => isJsonObjectValue(item))
    }
    return isJsonObjectValue(parsed)
  } catch {
    return false
  }
}

function addRequiredIssue(
  ctx: z.RefinementCtx,
  path: string,
  message: string
): void {
  ctx.addIssue({
    code: z.ZodIssueCode.custom,
    path: [path],
    message,
  })
}

export const channelFormSchema = z
  .object({
    name: z.string().min(1, ERROR_MESSAGES.REQUIRED_NAME),
    type: z.number().min(0, ERROR_MESSAGES.REQUIRED_TYPE),
    base_url: z.string().optional(),
    key: z.string(),
    openai_organization: z.string().optional(),
    models: z.string().min(1, ERROR_MESSAGES.REQUIRED_MODELS),
    group: z.array(z.string()).min(1, ERROR_MESSAGES.REQUIRED_GROUP),
    model_mapping: z
      .string()
      .optional()
      .refine(
        isOptionalModelMapping,
        'Model mapping must be a JSON object with string values'
      ),
    priority: z.number().optional(),
    weight: z.number().optional(),
    test_model: z.string().optional(),
    auto_ban: z.number().optional(),
    status: z.number(),
    status_code_mapping: z
      .string()
      .optional()
      .refine(
        isOptionalStatusCodeMapping,
        'Status code mapping must use valid HTTP status codes'
      ),
    tag: z.string().optional(),
    remark: z
      .string()
      .max(255, 'Remark must be less than 255 characters')
      .optional(),
    setting: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    param_override: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    header_override: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    settings: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    advanced_custom: z.string().optional(),
    // Task plugin channel (type 61): the bound plugin and the relay routes the
    // channel switched away from the plugin's defaults.
    task_plugin_key: z.string().max(30).optional(),
    plugin_routes: z.record(z.string(), z.boolean()).optional(),
    // The plugin config the channel stores in settings.plugin_config, checked
    // against the plugin's channelConfig schema.
    plugin_config: z.record(z.string(), z.unknown()).optional(),
    other: z.string().optional(),
    // Multi-key options (not sent to backend directly)
    multi_key_mode: z.enum(['single', 'batch', 'multi_to_single']).optional(),
    multi_key_type: z.enum(['random', 'polling', 'sticky']).optional(),
    batch_add_set_key_prefix_2_name: z.boolean().optional(),
    key_mode: z.enum(['append', 'replace']).optional(), // For editing multi-key channels
    // Channel extra settings (stored in setting JSON, not sent directly)
    force_format: z.boolean().optional(),
    thinking_to_content: z.boolean().optional(),
    proxy: z.string().optional(),
    http_protocol: z.enum(['auto', 'http1']).optional(),
    http2_connection_shards: z.number().int().optional(),
    egress_mode: z.enum(['default', 'fixed', 'pool']).optional(),
    egress_ids: z.array(z.string()).optional(),
    egress_strategy: z
      .enum([
        'fixed',
        'weighted_random',
        'sticky_conversation',
        'failover',
        'health_weighted',
      ])
      .optional(),
    egress_sticky_key: z.string().optional(),
    egress_failover_enabled: z.boolean().optional(),
    egress_required: z.boolean().optional(),
    pass_through_body_enabled: z.boolean().optional(),
    completion_sensitive_check_enabled: z.boolean().optional(),
    max_concurrency: z.number().int().min(0).optional(),
    concurrency_queue_wait_ms: z.number().int().min(0).optional(),
    disable_auto_ban_on_429: z.boolean().optional(),
    multi_key_sticky_enabled: z.boolean().optional(),
    multi_key_egress_id: z.string().optional(),
    multi_key_switch_cooldown_seconds: z.number().int().min(0).optional(),
    multi_key_per_key_limit_per_minute: z.number().int().min(0).optional(),
    system_prompt: z.string().optional(),
    system_prompt_override: z.boolean().optional(),
    // LOCAL-ONLY: 短冷却覆盖（null = 继承全局）与可用时段。
    cooldown_seconds: z.number().int().min(0).max(3600).nullable().optional(),
    schedule_enabled: z.boolean().optional(),
    schedule_timezone: z.string().optional(),
    // LOCAL-ONLY: 高峰跳过名单（渠道自己的模型名）。
    peak_skip_models: z.array(z.string()).optional(),
    schedule_windows: z
      .array(
        z.object({
          days: z.array(z.number().int().min(0).max(6)),
          start: z.string(),
          end: z.string(),
        })
      )
      .optional(),
    // Type-specific settings (stored in settings JSON)
    is_enterprise_account: z.boolean().optional(), // OpenRouter specific
    vertex_key_type: z.enum(['json', 'api_key']).optional(), // Vertex AI specific
    // LOCAL-ADAPT: upstream a0bf6a8a4 — api_key 模式可选的 project（不填则
    // 保留 express 形态 URL，填了就走部署 region）。
    vertex_project_id: z.string().optional(), // Vertex AI specific (api_key mode only)
    // LOCAL-ADAPT: upstream 94b521664 — Google 模型（Gemini、Imagen）请求路径版本。
    vertex_api_version: z.enum(['v1', 'v1beta1']).optional(), // Vertex AI Google model path version
    aws_key_type: z.enum(['ak_sk', 'api_key']).optional(), // AWS specific
    // LOCAL-ADAPT: upstream d03220473 — Mantle 接口为 opt-in，默认 invoke_model。
    aws_api_type: z.enum(['invoke_model', 'mantle']).optional(), // AWS specific
    azure_responses_version: z.string().optional(), // Azure specific
    // Field passthrough controls (stored in settings JSON)
    allow_service_tier: z.boolean().optional(), // OpenAI/Anthropic
    disable_store: z.boolean().optional(), // OpenAI only
    allow_safety_identifier: z.boolean().optional(), // OpenAI only
    allow_include_obfuscation: z.boolean().optional(), // OpenAI: include usage obfuscation
    allow_inference_geo: z.boolean().optional(), // OpenAI/Anthropic: inference geography
    allow_speed: z.boolean().optional(), // Anthropic: speed mode control
    claude_beta_query: z.boolean().optional(), // Anthropic: beta query passthrough
    // Upstream model update settings (stored in settings JSON)
    upstream_model_update_check_enabled: z.boolean().optional(),
    upstream_model_update_auto_sync_enabled: z.boolean().optional(),
    upstream_model_update_ignored_models: z.string().optional(),
  })
  .superRefine((data, ctx) => {
    if (
      [3, 8, 36, 45, CHANNEL_TYPE_NEW_API].includes(data.type) &&
      !data.base_url?.trim()
    ) {
      addRequiredIssue(
        ctx,
        'base_url',
        'Base URL is required for this channel type'
      )
    }

    if (data.type === CHANNEL_TYPE_ADVANCED_CUSTOM) {
      const advancedCustomConfig = parseAdvancedCustomConfig(
        data.advanced_custom
      )
      const advancedCustomError =
        validateAdvancedCustomConfig(advancedCustomConfig)
      if (advancedCustomError) {
        addRequiredIssue(ctx, 'advanced_custom', advancedCustomError.message)
      }
      if (
        advancedCustomConfigUsesRelativeUpstreamPath(advancedCustomConfig) &&
        !data.base_url?.trim()
      ) {
        addRequiredIssue(
          ctx,
          'base_url',
          'Base URL is required when an advanced route uses an upstream path'
        )
      }
      if (
        data.upstream_model_update_check_enabled === true &&
        !hasValidAdvancedCustomModelListRoute(advancedCustomConfig)
      ) {
        addRequiredIssue(
          ctx,
          'upstream_model_update_check_enabled',
          'OpenAI Models route is required to enable upstream model checks'
        )
      }
    }

    if ([3, 18, 21, 39, 41, 49].includes(data.type) && !data.other?.trim()) {
      addRequiredIssue(
        ctx,
        'other',
        'This channel type requires additional configuration'
      )
    }

    if (data.type === 57) {
      if (data.multi_key_mode && data.multi_key_mode !== 'single') {
        addRequiredIssue(
          ctx,
          'multi_key_mode',
          'Codex channels do not support batch creation'
        )
      }
      if (data.key?.trim() && !isCodexCredential(data.key)) {
        addRequiredIssue(
          ctx,
          'key',
          'Codex credential must be a JSON object with access_token and account_id'
        )
      }
    }

    if (
      data.type === 41 &&
      data.vertex_key_type === 'json' &&
      data.key?.trim() &&
      !isVertexJsonKey(data.key)
    ) {
      addRequiredIssue(
        ctx,
        'key',
        'Vertex AI service account key must be valid JSON'
      )
    }

    if (
      data.type === 41 &&
      data.vertex_key_type === 'api_key' &&
      data.multi_key_mode &&
      data.multi_key_mode !== 'single'
    ) {
      addRequiredIssue(
        ctx,
        'multi_key_mode',
        'Vertex AI API Key mode does not support batch creation'
      )
    }

    if (data.egress_mode === 'fixed' && !data.egress_ids?.[0]?.trim()) {
      addRequiredIssue(
        ctx,
        'egress_ids',
        'Select an egress node for fixed egress mode'
      )
    }
    if (
      data.egress_mode === 'pool' &&
      (data.egress_ids?.filter((id) => id.trim()).length || 0) < 2
    ) {
      addRequiredIssue(
        ctx,
        'egress_ids',
        'Select at least two egress nodes for pool mode'
      )
    }

    if (
      data.http_protocol !== undefined &&
      data.http_protocol !== HTTP_PROTOCOL_AUTO &&
      data.http_protocol !== HTTP_PROTOCOL_HTTP1
    ) {
      addRequiredIssue(
        ctx,
        'http_protocol',
        ERROR_MESSAGES.INVALID_HTTP_PROTOCOL
      )
    }

    if (
      data.http2_connection_shards !== undefined &&
      (data.http2_connection_shards < 1 ||
        data.http2_connection_shards > MAX_HTTP2_CONNECTION_SHARDS)
    ) {
      addRequiredIssue(
        ctx,
        'http2_connection_shards',
        ERROR_MESSAGES.INVALID_HTTP2_CONNECTION_SHARDS
      )
    }

    if (
      data.http_protocol === HTTP_PROTOCOL_HTTP1 &&
      data.http2_connection_shards !== undefined &&
      data.http2_connection_shards !== 1
    ) {
      addRequiredIssue(
        ctx,
        'http2_connection_shards',
        ERROR_MESSAGES.INVALID_HTTP1_WITH_SHARDS
      )
    }
  })

export type ChannelFormValues = z.infer<typeof channelFormSchema>

// ============================================================================
// Default Form Values
// ============================================================================

export const CHANNEL_FORM_DEFAULT_VALUES: ChannelFormValues = {
  name: '',
  type: 1,
  base_url: '',
  key: '',
  openai_organization: '',
  models: '',
  group: ['default'],
  model_mapping: '',
  priority: 0,
  weight: 0,
  test_model: '',
  auto_ban: 1,
  status: CHANNEL_STATUS.ENABLED,
  status_code_mapping: '',
  tag: '',
  remark: '',
  setting: '',
  param_override: '',
  header_override: '',
  settings: '{}',
  other: '',
  multi_key_mode: 'single',
  multi_key_type: 'random',
  batch_add_set_key_prefix_2_name: false,
  key_mode: 'append',
  // Channel extra settings
  force_format: false,
  thinking_to_content: false,
  proxy: '',
  http_protocol: HTTP_PROTOCOL_AUTO,
  http2_connection_shards: 1,
  egress_mode: 'default',
  egress_ids: [],
  egress_strategy: 'fixed',
  egress_sticky_key: '',
  egress_failover_enabled: false,
  egress_required: false,
  pass_through_body_enabled: false,
  completion_sensitive_check_enabled: false,
  max_concurrency: 0,
  concurrency_queue_wait_ms: 0,
  disable_auto_ban_on_429: false,
  multi_key_sticky_enabled: false,
  multi_key_egress_id: '',
  multi_key_switch_cooldown_seconds: 30,
  multi_key_per_key_limit_per_minute: 30,
  system_prompt: '',
  system_prompt_override: false,
  // LOCAL-ONLY: 短冷却覆盖（null = 继承全局）与可用时段。
  cooldown_seconds: null,
  schedule_enabled: false,
  schedule_timezone: 'Asia/Shanghai',
  schedule_windows: [],
  peak_skip_models: [],
  // Type-specific settings
  is_enterprise_account: false,
  vertex_key_type: 'json',
  vertex_project_id: '',
  vertex_api_version: 'v1',
  aws_key_type: 'ak_sk',
  aws_api_type: 'invoke_model',
  azure_responses_version: '',
  // Field passthrough controls
  allow_service_tier: false,
  disable_store: false,
  allow_safety_identifier: false,
  allow_include_obfuscation: false,
  allow_inference_geo: false,
  allow_speed: false,
  claude_beta_query: false,
  upstream_model_update_check_enabled: false,
  upstream_model_update_auto_sync_enabled: false,
  upstream_model_update_ignored_models: '',
  advanced_custom: '',
  task_plugin_key: '',
  plugin_routes: {},
  plugin_config: {},
}

// ============================================================================
// Transform Functions
// ============================================================================

/**
 * Transform Channel from API to Form default values
 */
export function transformChannelToFormDefaults(
  channel: Channel
): ChannelFormValues {
  // Parse channel extra settings from setting field
  let extraSettings: Pick<
    ChannelFormValues,
    | 'force_format'
    | 'thinking_to_content'
    | 'proxy'
    | 'http_protocol'
    | 'http2_connection_shards'
    | 'egress_mode'
    | 'egress_ids'
    | 'egress_strategy'
    | 'egress_sticky_key'
    | 'egress_failover_enabled'
    | 'egress_required'
    | 'pass_through_body_enabled'
    | 'completion_sensitive_check_enabled'
    | 'max_concurrency'
    | 'concurrency_queue_wait_ms'
    | 'disable_auto_ban_on_429'
    | 'multi_key_sticky_enabled'
    | 'multi_key_egress_id'
    | 'multi_key_switch_cooldown_seconds'
    | 'multi_key_per_key_limit_per_minute'
    | 'system_prompt'
    | 'system_prompt_override'
    | 'cooldown_seconds'
    | 'schedule_enabled'
    | 'schedule_timezone'
    | 'schedule_windows'
    | 'peak_skip_models'
    | 'task_plugin_key'
  > = {
    force_format: false,
    thinking_to_content: false,
    proxy: '',
    http_protocol: HTTP_PROTOCOL_AUTO,
    http2_connection_shards: 1,
    egress_mode: 'default',
    egress_ids: [],
    egress_strategy: 'fixed',
    egress_sticky_key: '',
    egress_failover_enabled: false,
    egress_required: false,
    pass_through_body_enabled: false,
    completion_sensitive_check_enabled: false,
    max_concurrency: 0,
    concurrency_queue_wait_ms: 0,
    disable_auto_ban_on_429: false,
    multi_key_sticky_enabled: false,
    multi_key_egress_id: '',
    multi_key_switch_cooldown_seconds: 30,
    multi_key_per_key_limit_per_minute: 30,
    system_prompt: '',
    system_prompt_override: false,
    cooldown_seconds: null,
    schedule_enabled: false,
    schedule_timezone: 'Asia/Shanghai',
    schedule_windows: [],
    peak_skip_models: [],
    task_plugin_key: '',
  }

  if (channel.setting) {
    try {
      const parsed = JSON.parse(channel.setting)
      extraSettings = {
        force_format: parsed.force_format || false,
        thinking_to_content: parsed.thinking_to_content || false,
        proxy: parsed.proxy || '',
        http_protocol: normalizeHttpProtocol(parsed.http_protocol),
        http2_connection_shards: normalizeHttp2ConnectionShards(
          parsed.http_protocol === HTTP_PROTOCOL_HTTP1
            ? 1
            : parsed.http2_connection_shards
        ),
        egress_mode:
          parsed.egress_mode === 'fixed' || parsed.egress_mode === 'pool'
            ? parsed.egress_mode
            : 'default',
        egress_ids: Array.isArray(parsed.egress_ids)
          ? parsed.egress_ids.filter((id: unknown) => typeof id === 'string')
          : [],
        egress_strategy: [
          'fixed',
          'weighted_random',
          'sticky_conversation',
          'failover',
          'health_weighted',
        ].includes(parsed.egress_strategy)
          ? parsed.egress_strategy
          : 'fixed',
        egress_sticky_key: parsed.egress_sticky_key || '',
        egress_failover_enabled: parsed.egress_failover_enabled || false,
        egress_required: parsed.egress_required || false,
        pass_through_body_enabled: parsed.pass_through_body_enabled || false,
        completion_sensitive_check_enabled:
          parsed.completion_sensitive_check_enabled || false,
        max_concurrency: parsed.max_concurrency ?? 0,
        concurrency_queue_wait_ms: parsed.concurrency_queue_wait_ms ?? 0,
        disable_auto_ban_on_429: parsed.disable_auto_ban_on_429 || false,
        multi_key_sticky_enabled: parsed.multi_key_sticky_enabled || false,
        multi_key_egress_id: parsed.multi_key_egress_id || '',
        multi_key_switch_cooldown_seconds:
          parsed.multi_key_switch_cooldown_seconds ?? 30,
        multi_key_per_key_limit_per_minute:
          parsed.multi_key_per_key_limit_per_minute ?? 30,
        system_prompt: parsed.system_prompt || '',
        system_prompt_override: parsed.system_prompt_override || false,
        cooldown_seconds:
          typeof parsed.cooldown_seconds === 'number'
            ? parsed.cooldown_seconds
            : null,
        schedule_enabled: parsed.schedule?.enabled === true,
        schedule_timezone:
          typeof parsed.schedule?.timezone === 'string' &&
          parsed.schedule.timezone !== ''
            ? parsed.schedule.timezone
            : 'Asia/Shanghai',
        schedule_windows: normalizeScheduleWindows(parsed.schedule?.windows),
        peak_skip_models: Array.isArray(parsed.peak_skip_models)
          ? parsed.peak_skip_models.filter(
              (model: unknown): model is string =>
                typeof model === 'string' && model.trim() !== ''
            )
          : [],
        task_plugin_key:
          typeof parsed.task_plugin_key === 'string'
            ? parsed.task_plugin_key.trim()
            : '',
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel setting:', error)
    }
  }

  // Parse type-specific settings from settings field
  let vertexKeyType: 'json' | 'api_key' = 'json'
  let vertexProjectId = ''
  let vertexApiVersion: 'v1' | 'v1beta1' = 'v1'
  let azureResponsesVersion = ''
  let isEnterpriseAccount = false
  let awsKeyType: 'ak_sk' | 'api_key' = 'ak_sk'
  let awsApiType: 'invoke_model' | 'mantle' = 'invoke_model'
  let allowServiceTier = false
  let disableStore = false
  let allowSafetyIdentifier = false
  let allowIncludeObfuscation = false
  let allowInferenceGeo = false
  let allowSpeed = false
  let claudeBetaQuery = false
  let upstreamModelUpdateCheckEnabled = false
  let upstreamModelUpdateAutoSyncEnabled = false
  let upstreamModelUpdateIgnoredModels = ''
  let advancedCustom = ''
  let pluginRoutes: Record<string, boolean> = {}
  let pluginConfig: Record<string, unknown> = {}

  if (channel.settings) {
    try {
      const parsed = JSON.parse(channel.settings)
      vertexKeyType = parsed.vertex_key_type || 'json'
      vertexProjectId = parsed.vertex_project_id || ''
      vertexApiVersion =
        parsed.vertex_api_version === 'v1beta1' ? 'v1beta1' : 'v1'
      azureResponsesVersion = parsed.azure_responses_version || ''
      isEnterpriseAccount = parsed.openrouter_enterprise === true
      awsKeyType = parsed.aws_key_type || 'ak_sk'
      awsApiType = parsed.aws_api_type || 'invoke_model'
      allowServiceTier = parsed.allow_service_tier === true
      disableStore = parsed.disable_store === true
      allowSafetyIdentifier = parsed.allow_safety_identifier === true
      allowIncludeObfuscation = parsed.allow_include_obfuscation === true
      allowInferenceGeo = parsed.allow_inference_geo === true
      allowSpeed = parsed.allow_speed === true
      claudeBetaQuery = parsed.claude_beta_query === true
      upstreamModelUpdateCheckEnabled =
        parsed.upstream_model_update_check_enabled === true
      upstreamModelUpdateAutoSyncEnabled =
        parsed.upstream_model_update_auto_sync_enabled === true
      upstreamModelUpdateIgnoredModels = Array.isArray(
        parsed.upstream_model_update_ignored_models
      )
        ? parsed.upstream_model_update_ignored_models.join(',')
        : ''
      if (parsed.advanced_custom) {
        advancedCustom = stringifyAdvancedCustomConfig(parsed.advanced_custom)
      }
      if (
        parsed.plugin_routes &&
        typeof parsed.plugin_routes === 'object' &&
        !Array.isArray(parsed.plugin_routes)
      ) {
        pluginRoutes = Object.entries(
          parsed.plugin_routes as Record<string, unknown>
        ).reduce<Record<string, boolean>>((routes, [key, value]) => {
          if (typeof value === 'boolean') routes[key] = value
          return routes
        }, {})
      }
      if (
        parsed.plugin_config &&
        typeof parsed.plugin_config === 'object' &&
        !Array.isArray(parsed.plugin_config)
      ) {
        pluginConfig = parsed.plugin_config as Record<string, unknown>
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel settings:', error)
    }
  }

  return {
    name: channel.name || '',
    type: channel.type,
    base_url: channel.base_url || '',
    key: '', // Never populate key from backend for security
    openai_organization: channel.openai_organization || '',
    models: channel.models || '',
    group: parseGroups(channel.group || 'default'),
    model_mapping: channel.model_mapping || '',
    priority: channel.priority || 0,
    weight: channel.weight || 0,
    test_model: channel.test_model || '',
    auto_ban: channel.auto_ban ?? 1,
    status: channel.status,
    status_code_mapping: channel.status_code_mapping || '',
    tag: channel.tag || '',
    remark: channel.remark || '',
    setting: channel.setting || '',
    param_override: channel.param_override || '',
    header_override: channel.header_override || '',
    settings: channel.settings || '{}',
    other: channel.other || '',
    multi_key_mode: 'single',
    multi_key_type: channel.channel_info.multi_key_mode || 'random',
    batch_add_set_key_prefix_2_name: false,
    key_mode: 'append', // Default to append mode for editing multi-key channels
    // Channel extra settings
    ...extraSettings,
    // Type-specific settings
    is_enterprise_account: isEnterpriseAccount,
    vertex_key_type: vertexKeyType,
    vertex_project_id: vertexProjectId,
    vertex_api_version: vertexApiVersion,
    azure_responses_version: azureResponsesVersion,
    aws_key_type: awsKeyType,
    aws_api_type: awsApiType,
    allow_service_tier: allowServiceTier,
    disable_store: disableStore,
    allow_include_obfuscation: allowIncludeObfuscation,
    allow_inference_geo: allowInferenceGeo,
    allow_speed: allowSpeed,
    claude_beta_query: claudeBetaQuery,
    allow_safety_identifier: allowSafetyIdentifier,
    upstream_model_update_check_enabled: upstreamModelUpdateCheckEnabled,
    upstream_model_update_auto_sync_enabled: upstreamModelUpdateAutoSyncEnabled,
    upstream_model_update_ignored_models: upstreamModelUpdateIgnoredModels,
    advanced_custom: advancedCustom,
    plugin_routes: pluginRoutes,
    plugin_config: pluginConfig,
  }
}

/**
 * Build the setting JSON string from form extra settings
 */
export function buildSettingJSON(formData: ChannelFormValues): string {
  const settingObj: Record<string, unknown> = {
    force_format: formData.force_format || false,
    thinking_to_content: formData.thinking_to_content || false,
    proxy: formData.proxy || '',
    egress_mode: formData.egress_mode || 'default',
    egress_ids:
      formData.egress_mode === 'fixed'
        ? formData.egress_ids?.filter((id) => id.trim()).slice(0, 1) || []
        : formData.egress_mode === 'pool'
          ? formData.egress_ids?.filter((id) => id.trim()) || []
          : [],
    egress_strategy:
      formData.egress_mode === 'pool'
        ? formData.egress_strategy || 'weighted_random'
        : 'fixed',
    egress_sticky_key: formData.egress_sticky_key || '',
    egress_failover_enabled:
      formData.egress_mode === 'pool' &&
      formData.egress_strategy === 'failover',
    egress_required: formData.egress_required || false,
    pass_through_body_enabled: formData.pass_through_body_enabled || false,
    completion_sensitive_check_enabled:
      formData.completion_sensitive_check_enabled || false,
    max_concurrency: formData.max_concurrency ?? 0,
    concurrency_queue_wait_ms: formData.concurrency_queue_wait_ms ?? 0,
    disable_auto_ban_on_429: formData.disable_auto_ban_on_429 || false,
    multi_key_sticky_enabled: formData.multi_key_sticky_enabled || false,
    multi_key_egress_id: formData.multi_key_egress_id || '',
    multi_key_switch_cooldown_seconds:
      formData.multi_key_switch_cooldown_seconds ?? 30,
    multi_key_per_key_limit_per_minute:
      formData.multi_key_per_key_limit_per_minute ?? 30,
    system_prompt: formData.system_prompt || '',
    system_prompt_override: formData.system_prompt_override || false,
  }
  // LOCAL-ONLY: null 表示继承全局短冷却；0 表示该渠道不启用；>0 为覆盖值。
  if (typeof formData.cooldown_seconds === 'number') {
    settingObj.cooldown_seconds = formData.cooldown_seconds
  }
  if (
    formData.schedule_enabled &&
    (formData.schedule_windows?.length ?? 0) > 0
  ) {
    settingObj.schedule = {
      enabled: true,
      timezone: formData.schedule_timezone || 'Asia/Shanghai',
      windows: formData.schedule_windows,
    }
  }
  // LOCAL-ONLY: 高峰跳过只在有名单时写入，未配置的渠道保持 setting JSON 不变。
  if ((formData.peak_skip_models?.length ?? 0) > 0) {
    settingObj.peak_skip_models = formData.peak_skip_models
  }
  // HTTP transport controls: omit default values so untouched channels keep
  // an equivalent setting JSON. Only http1 is written explicitly; shards are
  // written only when greater than 1.
  const httpProtocol = formData.http_protocol || HTTP_PROTOCOL_AUTO
  const httpShards = formData.http2_connection_shards ?? 1
  if (httpProtocol === HTTP_PROTOCOL_HTTP1) {
    settingObj.http_protocol = HTTP_PROTOCOL_HTTP1
  }
  if (httpShards > 1) {
    settingObj.http2_connection_shards = httpShards
  }
  // A task plugin channel names the plugin it runs on; its key lives in the
  // channel setting, so every other channel type leaves it out.
  const taskPluginKey = String(formData.task_plugin_key || '').trim()
  if (formData.type === CHANNEL_TYPE_TASK_PLUGIN && taskPluginKey) {
    settingObj.task_plugin_key = taskPluginKey
  }
  return JSON.stringify(settingObj)
}

/**
 * Build the settings JSON string (for type-specific config like vertex_key_type)
 */
function buildSettingsJSON(formData: ChannelFormValues): string {
  let settingsObj: Record<string, unknown> = {}

  // Try to parse existing settings first
  if (formData.settings && formData.settings !== '{}') {
    try {
      settingsObj = JSON.parse(formData.settings)
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse existing settings:', error)
    }
  }

  // Add vertex_key_type for Vertex AI channels (type 41)
  if (formData.type === 41) {
    settingsObj.vertex_key_type = formData.vertex_key_type || 'json'
    const vertexProjectId = formData.vertex_project_id?.trim()
    if (settingsObj.vertex_key_type === 'api_key' && vertexProjectId) {
      settingsObj.vertex_project_id = vertexProjectId
    } else {
      delete settingsObj.vertex_project_id
    }
    settingsObj.vertex_api_version = formData.vertex_api_version || 'v1'
  } else {
    delete settingsObj.vertex_key_type
    delete settingsObj.vertex_project_id
    delete settingsObj.vertex_api_version
  }

  // Add azure_responses_version for Azure channels (type 3)
  if (formData.type === 3 && formData.azure_responses_version) {
    settingsObj.azure_responses_version = formData.azure_responses_version
  } else if ('azure_responses_version' in settingsObj) {
    delete settingsObj.azure_responses_version
  }

  // Add enterprise account setting for OpenRouter (type 20)
  if (formData.type === 20) {
    settingsObj.openrouter_enterprise = formData.is_enterprise_account === true
  } else if ('openrouter_enterprise' in settingsObj) {
    delete settingsObj.openrouter_enterprise
  }

  // AWS interface selection is opt-in; existing channels retain InvokeModel.
  if (formData.type === 33) {
    settingsObj.aws_key_type = formData.aws_key_type || 'ak_sk'
    settingsObj.aws_api_type = formData.aws_api_type || 'invoke_model'
  } else {
    delete settingsObj.aws_key_type
    delete settingsObj.aws_api_type
  }

  // Field passthrough controls:
  // - OpenAI (type 1) and Anthropic (type 14): allow_service_tier
  // - OpenAI only: disable_store, allow_safety_identifier
  if (formData.type === 1 || formData.type === 14) {
    settingsObj.allow_service_tier = formData.allow_service_tier === true
  } else if ('allow_service_tier' in settingsObj) {
    delete settingsObj.allow_service_tier
  }

  if (formData.type === 1) {
    settingsObj.disable_store = formData.disable_store === true
    settingsObj.allow_safety_identifier =
      formData.allow_safety_identifier === true
    settingsObj.allow_include_obfuscation =
      formData.allow_include_obfuscation === true
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
  } else {
    if ('disable_store' in settingsObj) delete settingsObj.disable_store
    if ('allow_safety_identifier' in settingsObj)
      delete settingsObj.allow_safety_identifier
    if ('allow_include_obfuscation' in settingsObj)
      delete settingsObj.allow_include_obfuscation
    if (formData.type !== 14 && 'allow_inference_geo' in settingsObj)
      delete settingsObj.allow_inference_geo
  }

  // Anthropic (type 14): claude_beta_query, allow_inference_geo, allow_speed
  if (formData.type === 14) {
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
    settingsObj.allow_speed = formData.allow_speed === true
    settingsObj.claude_beta_query = formData.claude_beta_query === true
  } else {
    if ('allow_speed' in settingsObj) delete settingsObj.allow_speed
    if ('claude_beta_query' in settingsObj) delete settingsObj.claude_beta_query
  }

  // Upstream model update settings (for model-fetchable channel types)
  if (MODEL_FETCHABLE_TYPES.has(formData.type)) {
    settingsObj.upstream_model_update_check_enabled =
      formData.upstream_model_update_check_enabled === true
    settingsObj.upstream_model_update_auto_sync_enabled =
      settingsObj.upstream_model_update_check_enabled === true &&
      formData.upstream_model_update_auto_sync_enabled === true
    settingsObj.upstream_model_update_ignored_models = Array.from(
      new Set(
        String(formData.upstream_model_update_ignored_models || '')
          .split(',')
          .map((model) => model.trim())
          .filter(Boolean)
      )
    )
    if (
      !Array.isArray(settingsObj.upstream_model_update_last_detected_models) ||
      settingsObj.upstream_model_update_check_enabled !== true
    ) {
      settingsObj.upstream_model_update_last_detected_models = []
    }
    if (typeof settingsObj.upstream_model_update_last_check_time !== 'number') {
      settingsObj.upstream_model_update_last_check_time = 0
    }
  }

  if (formData.type === CHANNEL_TYPE_ADVANCED_CUSTOM) {
    const advancedCustomConfig = parseAdvancedCustomConfig(
      formData.advanced_custom
    )
    if (advancedCustomConfig) {
      settingsObj.advanced_custom = advancedCustomConfig
    }
  } else if ('advanced_custom' in settingsObj) {
    delete settingsObj.advanced_custom
  }

  // A task plugin channel switches its plugin's relay routes off and on; the
  // map holds only the routes switched away from the plugin's default.
  const pluginRoutes = formData.plugin_routes ?? {}
  if (
    formData.type === CHANNEL_TYPE_TASK_PLUGIN &&
    Object.keys(pluginRoutes).length > 0
  ) {
    settingsObj.plugin_routes = pluginRoutes
  } else {
    delete settingsObj.plugin_routes
  }

  // A plugin channel's config is the plugin's own; the gateway drops the
  // properties the plugin's channelConfig does not declare.
  const pluginConfig = formData.plugin_config ?? {}
  if (
    formData.type === CHANNEL_TYPE_TASK_PLUGIN &&
    Object.keys(pluginConfig).length > 0
  ) {
    settingsObj.plugin_config = pluginConfig
  } else {
    delete settingsObj.plugin_config
  }

  return JSON.stringify(settingsObj)
}

function normalizeBaseUrl(value: string | undefined): string {
  return String(value || '')
    .trim()
    .replace(/\/+$/, '')
}

/**
 * Transform form data to API payload for creating channel
 */
export function transformFormDataToCreatePayload(formData: ChannelFormValues): {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling' | 'sticky'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
} {
  const mode = formData.multi_key_mode || 'single'

  const channel: Partial<Channel> = {
    name: formData.name,
    type: formData.type,
    base_url: normalizeBaseUrl(formData.base_url) || null,
    key: formData.key,
    openai_organization: formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: formData.model_mapping || null,
    priority: formData.priority || null,
    weight: formData.weight || null,
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status: formData.status,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
  }

  // Clean up empty strings to null for optional fields
  Object.keys(channel).forEach((key) => {
    if (channel[key as keyof typeof channel] === '') {
      ;(channel as Record<string, unknown>)[key] = null
    }
  })

  return {
    mode,
    multi_key_mode:
      mode === 'multi_to_single' ? formData.multi_key_type : undefined,
    batch_add_set_key_prefix_2_name:
      mode === 'batch' ? formData.batch_add_set_key_prefix_2_name : undefined,
    channel,
  }
}

/**
 * Transform form data to API payload for updating channel
 */
export function transformFormDataToUpdatePayload(
  formData: ChannelFormValues,
  channelId: number
): Partial<Channel> {
  const payload: Partial<Channel> = {
    id: channelId,
    name: formData.name,
    type: formData.type,
    base_url: normalizeBaseUrl(formData.base_url) || null,
    openai_organization: formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: formData.model_mapping || null,
    priority: formData.priority ?? 0,
    weight: formData.weight ?? 0,
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    // LOCAL-ADAPT: 上游 rc.41 的 UpdateChannel 显式拒绝 body 携带 status
    // (controller/channel.go:1134 → "无效的参数")，启停必须走专用端点
    // POST /api/channel/:id/status；编辑表单不暴露 status 控件，故从更新
    // payload 中剥离该字段，避免编辑任意渠道都报"无效的参数"。
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
  }

  // Only include key if it was changed (not empty)
  if (formData.key && formData.key.trim()) {
    payload.key = formData.key
  }

  // Clean up empty strings to null for optional fields
  Object.keys(payload).forEach((key) => {
    if (payload[key as keyof typeof payload] === '') {
      ;(payload as Record<string, unknown>)[key] = null
    }
  })

  // Send explicit empty strings for nullable fields so GORM updates can clear them.
  payload.base_url = normalizeBaseUrl(formData.base_url) || ''
  payload.openai_organization = formData.openai_organization || ''
  payload.test_model = formData.test_model || ''
  payload.tag = formData.tag || ''
  payload.remark = formData.remark || ''
  payload.model_mapping = formData.model_mapping || ''
  payload.status_code_mapping = formData.status_code_mapping || ''
  payload.param_override = formData.param_override || ''
  payload.header_override = formData.header_override || ''

  return payload
}

// ============================================================================
// Validation Helpers
// ============================================================================

/**
 * Validate JSON string
 */
export function validateJSON(value: string): boolean {
  if (!value || value.trim() === '') return true
  try {
    JSON.parse(value)
    return true
  } catch {
    return false
  }
}

/**
 * Validate model mapping format
 */
export function validateModelMapping(value: string): boolean {
  if (!value || value.trim() === '') return true
  return validateJSON(value)
}

/**
 * Parse models string to array
 */
export function parseModels(models: string): string[] {
  if (!models) return []
  return models
    .split(',')
    .map((m) => m.trim())
    .filter((m) => m.length > 0)
}

/**
 * Parse groups string to array
 */
export function parseGroups(groups: string): string[] {
  if (!groups) return []
  return groups
    .split(',')
    .map((g) => g.trim())
    .filter((g) => g.length > 0)
}

/**
 * Format models array to string
 */
export function formatModels(models: string[]): string {
  return models.join(',')
}

/**
 * Format groups array to string
 */
export function formatGroups(groups: string[]): string {
  return groups.join(',')
}
