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
import { Info } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import {
  getLegalDocuments,
  updateLegalDocuments,
} from '@/features/local-ext/legal/api'
import { LEGAL_ENABLED_QUERY_KEY } from '@/features/local-ext/legal/links'
import type { LegalDocumentsUpdate } from '@/features/local-ext/legal/types'

import { SettingsSection } from '../lib/settings-section'

const LEGAL_DOCUMENTS_QUERY_KEY = ['ext-legal-documents'] as const

function LegalDocumentsEditor(props: {
  initialDocuments: LegalDocumentsUpdate
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [documents, setDocuments] = useState(props.initialDocuments)

  const saveMutation = useMutation({
    mutationFn: updateLegalDocuments,
    onSuccess: (saved) => {
      queryClient.setQueryData(LEGAL_DOCUMENTS_QUERY_KEY, saved)
      queryClient.invalidateQueries({ queryKey: LEGAL_ENABLED_QUERY_KEY })
      toast.success(t('Legal documents saved'))
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to save legal documents'))
    },
  })

  const updateDocument = (field: keyof LegalDocumentsUpdate, value: string) => {
    setDocuments((current) => ({ ...current, [field]: value }))
  }

  return (
    <>
      <div className='space-y-2'>
        <Label htmlFor='legal-refund-policy'>
          {t('Recharge, Balance and Refund Rules')}
        </Label>
        <Textarea
          id='legal-refund-policy'
          rows={10}
          className='max-h-[32rem] min-h-48 font-mono text-xs'
          value={documents.refund_policy}
          onChange={(event) =>
            updateDocument('refund_policy', event.target.value)
          }
        />
      </div>
      <div className='space-y-2'>
        <Label htmlFor='legal-usage-policy'>
          {t('API Usage and Content Safety Policy')}
        </Label>
        <Textarea
          id='legal-usage-policy'
          rows={10}
          className='max-h-[32rem] min-h-48 font-mono text-xs'
          value={documents.usage_policy}
          onChange={(event) =>
            updateDocument('usage_policy', event.target.value)
          }
        />
      </div>
      <div className='space-y-2'>
        <Label htmlFor='legal-service-specific-terms'>
          {t('Model and Upstream Service Notices')}
        </Label>
        <Textarea
          id='legal-service-specific-terms'
          rows={10}
          className='max-h-[32rem] min-h-48 font-mono text-xs'
          value={documents.service_specific_terms}
          onChange={(event) =>
            updateDocument('service_specific_terms', event.target.value)
          }
        />
      </div>
      <div className='flex justify-end'>
        <Button
          type='button'
          onClick={() => saveMutation.mutate(documents)}
          disabled={saveMutation.isPending}
        >
          {saveMutation.isPending ? t('Saving...') : t('Save Changes')}
        </Button>
      </div>
    </>
  )
}

export function LegalSettingsSection() {
  const { t } = useTranslation()
  const documentsQuery = useQuery({
    queryKey: LEGAL_DOCUMENTS_QUERY_KEY,
    queryFn: getLegalDocuments,
    retry: false,
    meta: { errorToast: false },
  })

  let content: ReactNode
  if (documentsQuery.isLoading) {
    content = (
      <div className='text-muted-foreground py-8 text-center text-sm'>
        {t('Loading...')}
      </div>
    )
  } else if (documentsQuery.isError && !documentsQuery.data) {
    content = (
      <div className='text-destructive flex items-center justify-between gap-3 rounded-lg border p-4 text-sm'>
        <span>{t('Failed to load legal documents')}</span>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => void documentsQuery.refetch()}
        >
          {t('Retry')}
        </Button>
      </div>
    )
  } else if (documentsQuery.data) {
    content = (
      <LegalDocumentsEditor
        initialDocuments={{
          refund_policy: documentsQuery.data.refund_policy,
          usage_policy: documentsQuery.data.usage_policy,
          service_specific_terms: documentsQuery.data.service_specific_terms,
        }}
      />
    )
  } else {
    content = null
  }

  return (
    <SettingsSection
      title={t('Legal Documents')}
      description={t(
        'Edit the refund policy, API usage policy, and service-specific terms shown on public pages.'
      )}
    >
      <div className='space-y-4'>
        <Alert>
          <Info data-icon='inline-start' />
          <AlertDescription>
            {t(
              'Lines containing "后台配置时应作为" are hidden on public pages. You may delete those internal notes from the text below.'
            )}
          </AlertDescription>
        </Alert>
        {content}
      </div>
    </SettingsSection>
  )
}
