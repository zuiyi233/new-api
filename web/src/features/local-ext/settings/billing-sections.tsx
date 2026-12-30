import { PeakWindowSection } from './peak-window/peak-window-section'

export const LOCAL_BILLING_SECTIONS = [
  {
    id: 'peak',
    titleKey: 'Peak window',
    build: () => <PeakWindowSection />,
  },
] as const
