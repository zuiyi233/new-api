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
import { useMemo, useState } from 'react'
import { Info, Plus, RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { SettingsSection } from '../../components/settings-section'
import { EgressNodeFormDialog } from './egress-node-form-dialog'
import { EgressNodeTable } from './egress-node-table'
import { filterSelectableEgressNodes } from './api'
import { useEgressNodes, useRefreshCurrentEgressNode } from './hooks'
import type { EgressNode } from './types'

export function EgressSettingsSection() {
  const { t } = useTranslation()
  const { data: nodes = [], isLoading } = useEgressNodes()
  const refreshMutation = useRefreshCurrentEgressNode()
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editingNode, setEditingNode] = useState<EgressNode | null>(null)

  const selectableCount = useMemo(
    () => filterSelectableEgressNodes(nodes).length,
    [nodes]
  )

  const openCreateDialog = () => {
    setEditingNode(null)
    setDialogOpen(true)
  }

  const openEditDialog = (node: EgressNode) => {
    setEditingNode(node)
    setDialogOpen(true)
  }

  return (
    <SettingsSection
      title={t('Egress nodes')}
      description={t(
        'Cluster nodes are discovered automatically. Use this page to confirm each node public IP and set per-node limits.'
      )}
    >
      <div className='flex flex-col gap-4'>
        <div className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
          <div className='text-muted-foreground text-sm'>
            {t('{{total}} nodes, {{selectable}} available for channel routing', {
              total: nodes.length,
              selectable: selectableCount,
            })}
          </div>
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => refreshMutation.mutate()}
              disabled={refreshMutation.isPending}
            >
              <RefreshCw className='mr-2 h-4 w-4' />
              {t('Refresh discovery')}
            </Button>
            <Button type='button' onClick={openCreateDialog}>
              <Plus data-icon='inline-start' />
              {t('Add manual egress')}
            </Button>
          </div>
        </div>

        <Alert>
          <Info data-icon='inline-start' />
          <AlertDescription>
            {t(
              'Deployed cluster nodes appear here automatically. Manual egress is only for extra proxy lines outside the cluster.'
            )}
          </AlertDescription>
        </Alert>

        <EgressNodeTable
          nodes={nodes}
          loading={isLoading}
          onEdit={openEditDialog}
        />
      </div>

      <EgressNodeFormDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        node={editingNode}
      />
    </SettingsSection>
  )
}
