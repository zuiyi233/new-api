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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import i18next from 'i18next'
import { toast } from 'sonner'
import {
  cleanupHistoricalEgressNodes,
  createEgressNode,
  deleteEgressNode,
  getEgressNodes,
  probeEgressNode,
  refreshCurrentEgressNode,
  updateEgressNode,
} from './api'
import type { EgressNodeFormValues } from './types'

export const egressQueryKeys = {
  list: ['egress-nodes'] as const,
}

export function useEgressNodes() {
  return useQuery({
    queryKey: egressQueryKeys.list,
    queryFn: async () => {
      const res = await getEgressNodes()
      return res.data ?? []
    },
  })
}

function useInvalidateEgressNodes() {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: egressQueryKeys.list })
}

export function useCreateEgressNode() {
  const invalidate = useInvalidateEgressNodes()
  return useMutation({
    mutationFn: (data: EgressNodeFormValues) => createEgressNode(data),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(i18next.t('Egress node saved'))
        invalidate()
      } else {
        toast.error(res.message || i18next.t('Failed to save egress node'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Failed to save egress node'))
    },
  })
}

export function useUpdateEgressNode() {
  const invalidate = useInvalidateEgressNodes()
  return useMutation({
    mutationFn: (input: { id: string; data: Partial<EgressNodeFormValues> }) =>
      updateEgressNode(input.id, input.data),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(i18next.t('Egress node saved'))
        invalidate()
      } else {
        toast.error(res.message || i18next.t('Failed to save egress node'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Failed to save egress node'))
    },
  })
}

export function useDeleteEgressNode() {
  const invalidate = useInvalidateEgressNodes()
  return useMutation({
    mutationFn: (id: string) => deleteEgressNode(id),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(i18next.t('Egress node deleted'))
        invalidate()
      } else {
        toast.error(res.message || i18next.t('Failed to delete egress node'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Failed to delete egress node'))
    },
  })
}

export function useDeleteEgressNodes() {
  const invalidate = useInvalidateEgressNodes()
  return useMutation({
    mutationFn: async (ids: string[]) => {
      const res = await cleanupHistoricalEgressNodes(ids)
      if (!res.success) {
        throw new Error(
          res.message ||
            i18next.t('{{count}} egress node(s) failed to delete', {
              count: ids.length,
            })
        )
      }
      return res
    },
    onSuccess: (res, ids) => {
      toast.success(
        i18next.t('{{count}} historical egress node(s) deleted', {
          count: res.data?.deleted ?? ids.length,
        })
      )
      invalidate()
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Failed to delete egress node'))
    },
  })
}

export function useRefreshCurrentEgressNode() {
  const invalidate = useInvalidateEgressNodes()
  return useMutation({
    mutationFn: refreshCurrentEgressNode,
    onSuccess: (res) => {
      if (res.success) {
        toast.success(i18next.t('Egress node discovery refreshed'))
        invalidate()
      } else {
        toast.error(res.message || i18next.t('Failed to refresh discovery'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Failed to refresh discovery'))
    },
  })
}

export function useProbeEgressNode() {
  const invalidate = useInvalidateEgressNodes()
  return useMutation({
    mutationFn: (id: string) => probeEgressNode(id),
    onSuccess: (res) => {
      invalidate()
      if (res.success) {
        toast.success(i18next.t('Egress probe succeeded'))
      } else {
        toast.error(res.message || i18next.t('Egress probe failed'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Egress probe failed'))
    },
  })
}
