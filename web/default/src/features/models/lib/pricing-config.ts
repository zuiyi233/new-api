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
import { normalizeJsonString } from '@/features/system-settings/models/utils'
import type { ModelSettings } from '@/features/system-settings/types'
import { safeJsonParse } from '@/features/system-settings/utils/json-parser'

export type PricingMode = 'per-token' | 'per-request'

export type PricingFields = {
  price?: string
  ratio?: string
  cacheRatio?: string
  completionRatio?: string
  imageRatio?: string
  audioRatio?: string
  audioCompletionRatio?: string
}

// Form state describing the pricing currently configured for one model name.
export type PricingConfig = {
  mode: PricingMode
  fields: PricingFields
  promptPrice: string
  completionPrice: string
  advancedOpen: boolean
}

// The seven system-option maps that hold model-name keyed pricing.
export type PricingMaps = {
  ModelPrice: Record<string, number>
  ModelRatio: Record<string, number>
  CacheRatio: Record<string, number>
  CompletionRatio: Record<string, number>
  ImageRatio: Record<string, number>
  AudioRatio: Record<string, number>
  AudioCompletionRatio: Record<string, number>
}

export const PRICING_MAP_KEYS: Array<keyof PricingMaps> = [
  'ModelPrice',
  'ModelRatio',
  'CacheRatio',
  'CompletionRatio',
  'ImageRatio',
  'AudioRatio',
  'AudioCompletionRatio',
]

export const EMPTY_PRICING_FIELDS: PricingFields = {
  price: '',
  ratio: '',
  cacheRatio: '',
  completionRatio: '',
  imageRatio: '',
  audioRatio: '',
  audioCompletionRatio: '',
}

export const EMPTY_PRICING_CONFIG: PricingConfig = {
  mode: 'per-token',
  fields: EMPTY_PRICING_FIELDS,
  promptPrice: '',
  completionPrice: '',
  advancedOpen: false,
}

function lookupModelRatio(
  rawMap: string,
  modelName: string
): number | undefined {
  return safeJsonParse<Record<string, number>>(rawMap, {
    fallback: {},
    silent: true,
  })[modelName]
}

// Pricing is not stored on the model row: it lives in system options as
// model-name keyed JSON maps, so it has to be read back out of those maps to
// populate the form. Both create and edit rely on this, because submit rebuilds
// the maps from the form and would otherwise drop pricing it never loaded.
export function readPricingConfig(
  settings: ModelSettings | null,
  modelName: string
): PricingConfig {
  if (!settings || !modelName) return EMPTY_PRICING_CONFIG

  const price = lookupModelRatio(settings.ModelPrice, modelName)
  const ratio = lookupModelRatio(settings.ModelRatio, modelName)
  const cacheRatio = lookupModelRatio(settings.CacheRatio, modelName)
  const completionRatio = lookupModelRatio(settings.CompletionRatio, modelName)
  const imageRatio = lookupModelRatio(settings.ImageRatio, modelName)
  const audioRatio = lookupModelRatio(settings.AudioRatio, modelName)
  const audioCompletionRatio = lookupModelRatio(
    settings.AudioCompletionRatio,
    modelName
  )

  // A fixed per-request price wins outright at billing time (see
  // GetModelRatioOrPrice), so a name that has one is shown, and saved back, as
  // price-only: the ratios alongside it are dead weight.
  if (price !== undefined && price !== null) {
    return {
      ...EMPTY_PRICING_CONFIG,
      mode: 'per-request',
      fields: { ...EMPTY_PRICING_FIELDS, price: price.toString() },
    }
  }

  let promptPrice = ''
  let completionPrice = ''
  if (ratio !== undefined && ratio !== null) {
    const tokenPrice = ratio * 2
    promptPrice = tokenPrice.toString()
    if (completionRatio !== undefined && completionRatio !== null) {
      completionPrice = (tokenPrice * completionRatio).toString()
    }
  }

  return {
    mode: 'per-token',
    fields: {
      price: '',
      ratio: ratio?.toString() || '',
      cacheRatio: cacheRatio?.toString() || '',
      completionRatio: completionRatio?.toString() || '',
      imageRatio: imageRatio?.toString() || '',
      audioRatio: audioRatio?.toString() || '',
      audioCompletionRatio: audioCompletionRatio?.toString() || '',
    },
    promptPrice,
    completionPrice,
    // Configured is not the same as non-zero: a 0 ratio (free cache reads, for
    // instance) still has to be visible rather than hidden behind the collapse.
    advancedOpen: [
      cacheRatio,
      imageRatio,
      audioRatio,
      audioCompletionRatio,
    ].some((value) => value !== undefined && value !== null),
  }
}

export function parsePricingMaps(settings: ModelSettings): PricingMaps {
  const parse = (raw: string): Record<string, number> =>
    safeJsonParse<Record<string, number>>(raw, {
      fallback: {},
      silent: true,
    })

  return {
    ModelPrice: parse(settings.ModelPrice),
    ModelRatio: parse(settings.ModelRatio),
    CacheRatio: parse(settings.CacheRatio),
    CompletionRatio: parse(settings.CompletionRatio),
    ImageRatio: parse(settings.ImageRatio),
    AudioRatio: parse(settings.AudioRatio),
    AudioCompletionRatio: parse(settings.AudioCompletionRatio),
  }
}

// The form counts as having entered pricing when any of the relevant fields
// hold a non-empty value. Note "0" is a valid, explicitly entered value: it is
// a non-empty string and therefore counts as configuration (this mirrors how
// the drawer distinguishes "cleared" from "zeroed").
export function hasPricingConfig(
  mode: PricingMode,
  fields: PricingFields
): boolean {
  if (mode === 'per-request') {
    return Boolean(fields.price && fields.price !== '')
  }
  return Boolean(
    fields.ratio ||
    fields.cacheRatio ||
    fields.completionRatio ||
    fields.imageRatio ||
    fields.audioRatio ||
    fields.audioCompletionRatio
  )
}

// Submit may only rewrite the pricing of the name whose pricing was actually
// read into the form (loadedPricingName), or of a name the user explicitly
// priced (hasConfig). A name the form never loaded may still have pricing
// configured elsewhere, and an untouched pricing section must not wipe it --
// that covers creating a model over an existing name, and renaming onto one.
export function shouldRewritePricing(params: {
  hasConfig: boolean
  finalModelName: string
  loadedPricingName: string
}): boolean {
  const { hasConfig, finalModelName, loadedPricingName } = params
  return hasConfig || finalModelName === loadedPricingName
}

function deleteNameFromAllMaps(maps: PricingMaps, modelName: string): void {
  for (const key of PRICING_MAP_KEYS) {
    delete maps[key][modelName]
  }
}

// Rebuild the seven pricing maps from the submitted form. Editing a model
// that is renamed still removes the old name's entries (that name's pricing
// was read into the form), while the new name's entries are only touched when
// the form speaks for it -- see shouldRewritePricing.
export function rebuildPricingMaps(params: {
  maps: PricingMaps
  isEditing: boolean
  oldModelName: string
  finalModelName: string
  loadedPricingName: string
  pricingMode: PricingMode
  fields: PricingFields
}): PricingMaps {
  const {
    maps,
    isEditing,
    oldModelName,
    finalModelName,
    loadedPricingName,
    pricingMode,
    fields,
  } = params

  const next: PricingMaps = {
    ModelPrice: { ...maps.ModelPrice },
    ModelRatio: { ...maps.ModelRatio },
    CacheRatio: { ...maps.CacheRatio },
    CompletionRatio: { ...maps.CompletionRatio },
    ImageRatio: { ...maps.ImageRatio },
    AudioRatio: { ...maps.AudioRatio },
    AudioCompletionRatio: { ...maps.AudioCompletionRatio },
  }

  // Remove old model name entries if model name changed (always, even if no
  // new config): the form loaded that name's pricing and speaks for it.
  if (isEditing && oldModelName && oldModelName !== finalModelName) {
    deleteNameFromAllMaps(next, oldModelName)
  }

  const hasConfig = hasPricingConfig(pricingMode, fields)

  // Rebuild this model name's entries from the form, but only when the form
  // speaks for that name: it loaded the name's pricing when the drawer opened,
  // so clearing every field means "remove pricing", or the user typed pricing
  // in, which then wins outright (this is also what replaces the old entries
  // across a mode switch).
  if (shouldRewritePricing({ hasConfig, finalModelName, loadedPricingName })) {
    deleteNameFromAllMaps(next, finalModelName)
  }

  if (hasConfig) {
    if (pricingMode === 'per-request' && fields.price && fields.price !== '') {
      next.ModelPrice[finalModelName] = Number.parseFloat(fields.price)
    } else if (pricingMode === 'per-token') {
      if (fields.ratio && fields.ratio !== '') {
        next.ModelRatio[finalModelName] = Number.parseFloat(fields.ratio)
      }
      if (fields.cacheRatio && fields.cacheRatio !== '') {
        next.CacheRatio[finalModelName] = Number.parseFloat(fields.cacheRatio)
      }
      if (fields.completionRatio && fields.completionRatio !== '') {
        next.CompletionRatio[finalModelName] = Number.parseFloat(
          fields.completionRatio
        )
      }
      if (fields.imageRatio && fields.imageRatio !== '') {
        next.ImageRatio[finalModelName] = Number.parseFloat(fields.imageRatio)
      }
      if (fields.audioRatio && fields.audioRatio !== '') {
        next.AudioRatio[finalModelName] = Number.parseFloat(fields.audioRatio)
      }
      if (fields.audioCompletionRatio && fields.audioCompletionRatio !== '') {
        next.AudioCompletionRatio[finalModelName] = Number.parseFloat(
          fields.audioCompletionRatio
        )
      }
    }
  }

  return next
}

// Diff the rebuilt maps against the stored system options and return only the
// options whose serialized value actually changed, in canonical save order.
export function computePricingOptionUpdates(
  settings: ModelSettings,
  nextMaps: PricingMaps
): Array<{ key: keyof PricingMaps; value: string }> {
  const updates: Array<{ key: keyof PricingMaps; value: string }> = []

  for (const key of PRICING_MAP_KEYS) {
    const newValue = normalizeJsonString(JSON.stringify(nextMaps[key]))
    if (newValue !== normalizeJsonString(settings[key])) {
      updates.push({ key, value: newValue })
    }
  }

  return updates
}

// Apply each option update one by one. The model row and the pricing options
// are not saved atomically, so a failing option must not abort the remaining
// updates, and the caller gets back exactly which keys failed to report
// partial success accurately.
export async function applyPricingOptionUpdates(
  apply: (update: {
    key: keyof PricingMaps
    value: string
  }) => Promise<unknown>,
  updates: Array<{ key: keyof PricingMaps; value: string }>
): Promise<Array<keyof PricingMaps>> {
  const failedKeys: Array<keyof PricingMaps> = []
  for (const update of updates) {
    try {
      await apply(update)
    } catch {
      failedKeys.push(update.key)
    }
  }
  return failedKeys
}
