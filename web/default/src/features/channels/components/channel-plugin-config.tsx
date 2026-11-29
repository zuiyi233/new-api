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
import { RequestPluginConfigForm } from '@/features/task-plugins/components/request-plugin-config-form'
import type {
  RequestPluginConfigDraft,
  RequestPluginFieldError,
} from '@/features/task-plugins/lib/request-plugins'
import type { RequestPluginConfigSchema } from '@/features/task-plugins/types'

type ChannelPluginConfigProps = {
  schema: RequestPluginConfigSchema
  draft: RequestPluginConfigDraft
  errors: Record<string, RequestPluginFieldError>
  /** Before a save is tried, only fields already edited show their problem. */
  showAllErrors?: boolean
  disabled?: boolean
  /** The models a value-per-model field offers. */
  models?: string[]
  onChange: (draft: RequestPluginConfigDraft) => void
}

/**
 * The config a plugin channel stores in `settings.plugin_config`, generated
 * from the plugin's `channelConfig` schema. The gateway checks it again when
 * the channel is saved.
 */
export function ChannelPluginConfig(props: ChannelPluginConfigProps) {
  return (
    <RequestPluginConfigForm
      schema={props.schema}
      draft={props.draft}
      errors={props.errors}
      showAllErrors={props.showAllErrors}
      disabled={props.disabled}
      models={props.models}
      onChange={props.onChange}
    />
  )
}
