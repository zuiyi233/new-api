import type { ReactNode } from 'react'

import { SettingsSection as UpstreamSettingsSection } from '@/features/system-settings/components/settings-section'

type LocalSettingsSectionProps = {
  title: string
  description?: string
  children: ReactNode
  className?: string
}

export function SettingsSection(props: LocalSettingsSectionProps) {
  return (
    <UpstreamSettingsSection title={props.title} className={props.className}>
      {props.description ? (
        <p className='text-muted-foreground text-sm'>{props.description}</p>
      ) : null}
      {props.children}
    </UpstreamSettingsSection>
  )
}
