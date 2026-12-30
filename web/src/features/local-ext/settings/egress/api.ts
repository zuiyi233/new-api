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
  EgressNode,
  EgressNodeFormValues,
  EgressNodeResponse,
  EgressNodesResponse,
  EgressProbeResponse,
} from './types'

export async function getEgressNodes(): Promise<EgressNodesResponse> {
  const res = await api.get('/api/egress-nodes/')
  return res.data
}

export async function createEgressNode(
  data: EgressNodeFormValues
): Promise<EgressNodeResponse> {
  const res = await api.post('/api/egress-nodes/', data)
  return res.data
}

export async function updateEgressNode(
  id: string,
  data: Partial<EgressNodeFormValues>
): Promise<EgressNodeResponse> {
  const res = await api.put(`/api/egress-nodes/${id}`, data)
  return res.data
}

export async function deleteEgressNode(
  id: string
): Promise<{ success: boolean; message?: string }> {
  const res = await api.delete(`/api/egress-nodes/${id}`)
  return res.data
}

export async function cleanupHistoricalEgressNodes(
  ids: string[]
): Promise<{ success: boolean; message?: string; data?: { deleted: number } }> {
  const res = await api.post('/api/egress-nodes/cleanup/historical', { ids })
  return res.data
}

export async function refreshCurrentEgressNode(): Promise<EgressNodeResponse> {
  const res = await api.post('/api/egress-nodes/heartbeat/current')
  return res.data
}

export async function probeEgressNode(
  id: string
): Promise<EgressProbeResponse> {
  const res = await api.post(`/api/egress-nodes/${id}/probe`)
  return res.data
}

export function filterSelectableEgressNodes(nodes: EgressNode[]): EgressNode[] {
  return nodes.filter(
    (node) =>
      node.enabled &&
      node.runtime_status !== 'offline' &&
      (node.proxy_configured ||
        (node.source === 'auto_discovered' && node.probe_supported))
  )
}
