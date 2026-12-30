import { RegistrationCodeRequiredSection } from '../registration-code/registration-code-required-section'
import { LegalSettingsSection } from './legal/legal-settings-section'
import { OIDCHubClientsSection } from './oidc-hub-clients/oidc-hub-clients-section'

export const LOCAL_AUTH_SECTIONS = [
  {
    id: 'registration-code-required',
    titleKey: 'Registration Code Required',
    build: () => <RegistrationCodeRequiredSection />,
  },
  {
    id: 'oidc-hub-clients',
    titleKey: 'OIDC Hub Clients',
    build: () => <OIDCHubClientsSection />,
  },
  {
    id: 'legal-documents',
    titleKey: 'Legal Documents',
    build: () => <LegalSettingsSection />,
  },
] as const
