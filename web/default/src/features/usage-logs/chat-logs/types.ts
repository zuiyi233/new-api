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

export type ChatLog = {
  id: number
  request_id: string
  created_at: number
  user_id: number
  token_id: number
  token_name: string
  group: string
  origin_model: string
  upstream_model: string
  channel_id: number
  channel_name: string
  channel_type: number
  is_stream: boolean
  retry_count: number
  used_channels: string
  conversion_chain: string
  relay_format: string
  request_body: string
  response_body: string
  latency_ms: number
}

export type GetChatLogsParams = {
  page?: number
  page_size?: number
  channel_id?: number
  group?: string
  model?: string
}

export type GetChatLogsResponse = {
  success: boolean
  message?: string
  data?: ChatLog[]
  total?: number
}

export type ChatLogConfig = {
  success: boolean
  message?: string
  channels?: number[]
  groups?: string[]
  enabled?: boolean
}

export type UpdateChatLogConfigRequest = {
  channels: number[]
  groups: string[]
}

export type UpdateChatLogConfigResponse = {
  success: boolean
  message?: string
}
