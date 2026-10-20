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
import { Route } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { StatusBadge } from '@/components/status-badge'
import { getModelCategory } from '@/features/channels/lib/model-categories'

interface ModelBadgeProps {
  modelName: string
  actualModel?: string
  className?: string
}

interface ModelProvider {
  icon: string
  label: string
}

const CATEGORY_TO_PROVIDER: Record<string, ModelProvider> = {
  OpenAI: { icon: 'OpenAI.Color', label: 'OpenAI' },
  Anthropic: { icon: 'Claude.Color', label: 'Claude' },
  Gemini: { icon: 'Gemini.Color', label: 'Gemini' },
  xAI: { icon: 'Grok.Color', label: 'Grok' },
  DeepSeek: { icon: 'DeepSeek.Color', label: 'DeepSeek' },
  Qwen: { icon: 'Qwen.Color', label: 'Qwen' },
  Doubao: { icon: 'Doubao.Color', label: 'Doubao' },
  Moonshot: { icon: 'Moonshot.Color', label: 'Moonshot' },
  Mistral: { icon: 'Mistral.Color', label: 'Mistral' },
  Meta: { icon: 'Meta.Color', label: 'Meta' },
  Cohere: { icon: 'Cohere.Color', label: 'Cohere' },
  // LOCAL-ADAPT: upstream f92c57650 — resolve clef models to the Cloudflare
  // brand icon instead of falling back to the plain dot.
  Cloudflare: { icon: 'Cloudflare.Color', label: 'Cloudflare' },
}

function resolveModelProvider(modelName: string): ModelProvider | null {
  const category = getModelCategory(modelName)
  return CATEGORY_TO_PROVIDER[category] ?? null
}

function ModelBadgeContent(props: ModelBadgeProps) {
  const provider = resolveModelProvider(props.modelName)

  return (
    <StatusBadge
      copyText={props.modelName}
      size='sm'
      showDot={!provider}
      autoColor={provider ? undefined : props.modelName}
      className={cn(
        'border-border/60 bg-muted/30 h-6 max-w-none gap-1.5 rounded-md border px-2 [font-family:var(--font-body)]',
        provider && 'text-foreground',
        props.className
      )}
    >
      <span className='flex max-w-none items-center gap-1.5'>
        {provider && (
          <span
            className='flex size-3.5 shrink-0 items-center justify-center'
            title={provider.label}
            aria-label={provider.label}
          >
            {getLobeIcon(provider.icon, 14)}
          </span>
        )}
        <span className='whitespace-nowrap'>{props.modelName}</span>
      </span>
    </StatusBadge>
  )
}

export function ModelBadge(props: ModelBadgeProps) {
  const { t } = useTranslation()

  if (!props.actualModel) {
    return <ModelBadgeContent {...props} />
  }

  return (
    <Popover>
      <PopoverTrigger
        render={
          <button type='button' className='inline-flex items-center gap-1' />
        }
      >
        <ModelBadgeContent {...props} />
        <Route className='text-muted-foreground size-3 shrink-0' />
      </PopoverTrigger>
      <PopoverContent className='w-72'>
        <div className='space-y-2'>
          <div className='flex items-start justify-between gap-3'>
            <span className='text-muted-foreground text-xs'>
              {t('Request Model:')}
            </span>
            <span className='truncate font-mono text-xs font-medium'>
              {props.modelName}
            </span>
          </div>
          <div className='flex items-start justify-between gap-3'>
            <span className='text-muted-foreground text-xs'>
              {t('Actual Model:')}
            </span>
            <span className='truncate font-mono text-xs font-medium'>
              {props.actualModel}
            </span>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  )
}
