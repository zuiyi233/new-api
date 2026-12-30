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
import { Link } from '@tanstack/react-router'
import { Fragment } from 'react'
import { useTranslation } from 'react-i18next'

import { useEnabledLegalDocuments } from './links'

type LegalFooterLinksProps = {
  leadingSeparator?: boolean
}

const LOCAL_ONLY_LEGAL_KEYS = new Set([
  'refund-policy',
  'usage-policy',
  'service-specific-terms',
])

export function LegalFooterLinks(props: LegalFooterLinksProps) {
  const { t } = useTranslation()
  const documents = useEnabledLegalDocuments()

  if (documents.length === 0) {
    return null
  }

  return (
    <>
      {documents.map((document, index) => (
        <Fragment key={document.key}>
          {(props.leadingSeparator || index > 0) && (
            <span aria-hidden='true' className='text-muted-foreground/30'>
              ·
            </span>
          )}
          <Link
            to={document.href}
            className='hover:text-foreground transition-colors duration-200'
          >
            {t(document.labelKey)}
          </Link>
        </Fragment>
      ))}
    </>
  )
}

export function LocalLegalExtraLinks(props: LegalFooterLinksProps) {
  const { t } = useTranslation()
  const documents = useEnabledLegalDocuments().filter((document) =>
    LOCAL_ONLY_LEGAL_KEYS.has(document.key)
  )

  if (documents.length === 0) {
    return null
  }

  return (
    <>
      {documents.map((document, index) => (
        <Fragment key={document.key}>
          {(props.leadingSeparator || index > 0) && (
            <span aria-hidden='true' className='text-muted-foreground/30'>
              ·
            </span>
          )}
          <Link
            to={document.href}
            className='hover:text-foreground transition-colors duration-200'
          >
            {t(document.labelKey)}
          </Link>
        </Fragment>
      ))}
    </>
  )
}
