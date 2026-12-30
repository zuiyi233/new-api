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
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { CompensationEvidence } from '../types'
import { DEFAULT_REVIEW_WARNING } from '../utils'

function EvidenceValue(props: { label: string; value?: string | number }) {
  if (props.value === undefined || props.value === '') return null
  return (
    <div className='grid gap-1 text-sm'>
      <dt className='text-muted-foreground'>{props.label}</dt>
      <dd className='break-all font-mono text-xs'>{String(props.value)}</dd>
    </div>
  )
}

export function CompensationWarningBanner(props: { warning?: string }) {
  const { t } = useTranslation()
  const warning = props.warning || t(DEFAULT_REVIEW_WARNING)
  return (
    <div
      role='alert'
      className='border-destructive/50 bg-destructive/10 text-destructive flex gap-2 rounded-lg border px-3 py-2 text-sm'
    >
      <ShieldAlert className='mt-0.5 size-4 shrink-0' aria-hidden='true' />
      <div className='space-y-1'>
        <p className='font-medium'>{t('Manual verification required')}</p>
        <p className='text-foreground/90'>{warning}</p>
        <p className='text-foreground/90'>
          {t(
            'Only wallet quota is compensated. Subscription and token usage are not changed; verify them separately.'
          )}
        </p>
      </div>
    </div>
  )
}

export function CompensationEvidencePanel(props: {
  evidence: CompensationEvidence | null
  raw: string
  compact?: boolean
}) {
  const { t } = useTranslation()
  const evidence = props.evidence
  return (
    <div className='space-y-3'>
      <CompensationWarningBanner warning={evidence?.review_warning} />
      {evidence ? (
        <dl className='grid gap-3 rounded-lg border p-3 sm:grid-cols-2'>
          <EvidenceValue label={t('Request ID')} value={evidence.request_id} />
          <EvidenceValue label={t('User ID')} value={evidence.user_id} />
          <EvidenceValue
            label={t('Error log ID')}
            value={evidence.error_log_id}
          />
          <EvidenceValue label={t('Token ID')} value={evidence.token_id} />
          <EvidenceValue
            label={t('Status code')}
            value={evidence.status_code}
          />
          <EvidenceValue label={t('Error code')} value={evidence.error_code} />
          <EvidenceValue label={t('Error type')} value={evidence.error_type} />
          <EvidenceValue label={t('Model')} value={evidence.model_name} />
          <EvidenceValue
            label={t('Channel ID')}
            value={evidence.channel_id}
          />
          <EvidenceValue
            label={t('Request path')}
            value={evidence.request_path}
          />
          <EvidenceValue
            label={t('Log time')}
            value={evidence.log_created_at}
          />
          <EvidenceValue
            label={t('Empty failure')}
            value={evidence.empty_failure ? 'true' : undefined}
          />
          {evidence.message_excerpt ? (
            <div className='grid gap-1 text-sm sm:col-span-2'>
              <dt className='text-muted-foreground'>{t('Message excerpt')}</dt>
              <dd className='bg-muted max-h-40 overflow-auto rounded p-2 font-mono text-xs break-all whitespace-pre-wrap'>
                {evidence.message_excerpt}
              </dd>
            </div>
          ) : null}
          {evidence.other_parse_error ? (
            <EvidenceValue
              label={t('Other parse error')}
              value={evidence.other_parse_error}
            />
          ) : null}
        </dl>
      ) : (
        <p className='text-muted-foreground text-sm'>
          {t('No structured evidence recorded.')}
        </p>
      )}
      {!props.compact && props.raw ? (
        <details className='rounded-lg border p-3 text-sm'>
          <summary className='cursor-pointer font-medium'>
            {t('Read-only raw evidence JSON')}
          </summary>
          <pre className='bg-muted mt-2 max-h-64 overflow-auto rounded p-2 font-mono text-xs break-all whitespace-pre-wrap'>
            {props.raw}
          </pre>
        </details>
      ) : null}
    </div>
  )
}

