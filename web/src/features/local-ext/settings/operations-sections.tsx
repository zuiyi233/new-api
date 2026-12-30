import { EgressSettingsSection } from './egress'

export const LOCAL_OPERATIONS_SECTIONS = [
  {
    id: 'egress',
    titleKey: 'Egress nodes',
    build: () => <EgressSettingsSection />,
  },
] as const
