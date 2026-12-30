import { ConcurrencySettingsSection } from './concurrency/concurrency-settings-section'

export const LOCAL_SECURITY_SECTIONS = [
  {
    id: 'concurrency-limit',
    titleKey: 'User Concurrency Limit',
    build: () => <ConcurrencySettingsSection />,
  },
] as const
