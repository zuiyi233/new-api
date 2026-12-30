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
import { api } from '@/lib/api'

import type {
  ChatLogConfig,
  GetChatLogsParams,
  GetChatLogsResponse,
  UpdateChatLogConfigRequest,
  UpdateChatLogConfigResponse,
} from './types'

export async function getChatLogs(
  params: GetChatLogsParams = {}
): Promise<GetChatLogsResponse> {
  const queryParams = new URLSearchParams()
  const entries: Record<string, string | number | undefined> = {
    page: params.page ?? 1,
    page_size: params.page_size ?? 20,
    channel_id: params.channel_id,
    group: params.group,
    model: params.model,
  }
  for (const [key, value] of Object.entries(entries)) {
    if (value !== undefined && value !== '') {
      queryParams.append(key, String(value))
    }
  }
  const res = await api.get(`/api/chat-log/?${queryParams}`)
  return res.data
}

export async function getChatLogConfig(): Promise<ChatLogConfig> {
  const res = await api.get('/api/chat-log/config')
  return res.data
}

export async function updateChatLogConfig(
  body: UpdateChatLogConfigRequest
): Promise<UpdateChatLogConfigResponse> {
  const res = await api.post('/api/chat-log/config', body)
  return res.data
}
