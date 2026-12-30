import { OIDCHubClientsSection } from './oidc-hub-clients/oidc-hub-clients-section'

export const LOCAL_AUTH_SECTIONS = [
  {
    id: 'oidc-hub-clients',
    titleKey: 'OIDC Hub Clients',
    build: () => <OIDCHubClientsSection />,
  },
] as const
