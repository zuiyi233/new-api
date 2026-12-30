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
import * as z from 'zod'
import type { TFunction } from 'i18next'

export type EgressNodeSource = 'auto_discovered' | 'manual' | 'imported'

export interface EgressNode {
  id: string
  name: string
  region: string
  source: EgressNodeSource
  cluster_node_name: string
  cluster_role: string
  allowed_cluster_node_names: string
  last_seen_at: number
  detected_public_ip: string
  proxy_configured: boolean
  proxy_url?: string
  enabled: boolean
  weight: number
  max_concurrency: number
  max_rps: number
  max_rpm: number
  queue_wait_ms: number
  failure_cooldown_seconds: number
  health_check_url: string
  sticky_allowed: boolean
  notes: string
  created_at: number
  updated_at: number
  runtime_status: string
  cooling: boolean
  cooldown_remaining_seconds: number
  success_count: number
  failure_count: number
  limit_hit_count: number
  concurrency_inflight: number
  concurrency_remaining: number
  rps_current: number
  rps_remaining: number
  rpm_current: number
  rpm_remaining: number
  last_probe_at: number
  last_probe_success: boolean
  last_probe_status_code: number
  last_probe_error: string
  probe_supported: boolean
  probe_unsupported_reason: string
}

export interface EgressNodesResponse {
  success: boolean
  message?: string
  data?: EgressNode[]
}

export interface EgressNodeResponse {
  success: boolean
  message?: string
  data?: EgressNode
}

export interface EgressProbeResult {
  egress_id: string
  success: boolean
  status_code: number
  detected_public_ip?: string
  error?: string
  checked_at: number
}

export interface EgressProbeResponse {
  success: boolean
  message?: string
  data?: EgressProbeResult
}

export const createEgressNodeFormSchema = (t: TFunction) => z.object({
  id: z
    .string()
    .min(1, t('Egress node ID is required'))
    .regex(
      /^[a-zA-Z0-9_-]+$/,
      t('Only letters, numbers, hyphens, and underscores are allowed')
    ),
  name: z.string().min(1, t('Egress node name is required')),
  region: z.string().optional().default(''),
  source: z
    .enum(['auto_discovered', 'manual', 'imported'])
    .default('manual'),
  cluster_node_name: z.string().optional().default(''),
  cluster_role: z.string().optional().default(''),
  detected_public_ip: z.string().optional().default(''),
  proxy_url: z.string().optional().default(''),
  enabled: z.boolean().default(true),
  weight: z.coerce.number().int().min(1).default(100),
  max_concurrency: z.coerce.number().int().min(0).default(0),
  max_rps: z.coerce.number().int().min(0).default(0),
  max_rpm: z.coerce.number().int().min(0).default(0),
  queue_wait_ms: z.coerce.number().int().min(0).default(0),
  failure_cooldown_seconds: z.coerce.number().int().min(1).default(30),
  health_check_url: z.string().optional().default(''),
  sticky_allowed: z.boolean().default(true),
  notes: z.string().optional().default(''),
})

export type EgressNodeFormValues = z.infer<
  ReturnType<typeof createEgressNodeFormSchema>
>

export function buildEgressNodeFormDefaults(
  node?: EgressNode | null
): EgressNodeFormValues {
  return {
    id: node?.id ?? '',
    name: node?.name ?? '',
    region: node?.region ?? '',
    source: node?.source ?? 'manual',
    cluster_node_name: node?.cluster_node_name ?? '',
    cluster_role: node?.cluster_role ?? '',
    detected_public_ip: node?.detected_public_ip ?? '',
    proxy_url: '',
    enabled: node?.enabled ?? true,
    weight: node?.weight ?? 100,
    max_concurrency: node?.max_concurrency ?? 0,
    max_rps: node?.max_rps ?? 0,
    max_rpm: node?.max_rpm ?? 0,
    queue_wait_ms: node?.queue_wait_ms ?? 0,
    failure_cooldown_seconds: node?.failure_cooldown_seconds ?? 30,
    health_check_url: node?.health_check_url ?? '',
    sticky_allowed: node?.sticky_allowed ?? true,
    notes: node?.notes ?? '',
  }
}
