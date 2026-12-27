import type { GlobalIndex, HoldRecord } from '../types/registry'

interface CatalogueResponse {
  holds: HoldRecord[]
  manufacturers: string[]
  hold_types: string[]
}

/**
 * Load the catalogue from the backend and turn it into the GlobalIndex the website expects,
 * so buildRegistryView stays unchanged. Values that are missing, empty or "unknown" (ignoring
 * case) are reported as needing attention.
 */
export async function fetchCatalogue(signal?: AbortSignal): Promise<GlobalIndex> {
  const response = await fetch('/api/catalogue', { signal }).catch((error: unknown) => {
    if (signal?.aborted) throw error
    throw new Error('The server did not answer. Please check your connection and try again.')
  })
  if (response.status === 503) {
    throw new Error('The catalogue is not ready yet. Please try again in a moment.')
  }
  if (!response.ok) {
    throw new Error(`The catalogue did not answer (${response.status}).`)
  }
  const data = (await response.json()) as CatalogueResponse
  return toGlobalIndex(data)
}

function isUnknown(value: unknown): boolean {
  return (
    value === null ||
    value === undefined ||
    (typeof value === 'string' &&
      (value.trim() === '' || value.trim().toLowerCase() === 'unknown'))
  )
}

function toGlobalIndex(data: CatalogueResponse): GlobalIndex {
  const holds = data.holds

  const unknownManufacturer = holds.filter((h) => isUnknown(h.manufacturer)).map((h) => h.hold_id)
  const unknownHoldType = holds.filter((h) => isUnknown(h.type)).map((h) => h.hold_id)
  const unknownModel = holds.filter((h) => isUnknown(h.model)).map((h) => h.hold_id)

  const attention = new Set([
    ...unknownManufacturer,
    ...unknownHoldType,
    ...unknownModel,
  ])

  return {
    project: 'climbing-holds',
    allowed_references: {
      manufacturers: data.manufacturers,
      hold_types: data.hold_types,
    },
    stats: {
      total_holds: holds.length,
      to_identify: attention.size,
    },
    needs_attention: {
      unknown_manufacturer: unknownManufacturer,
      unknown_hold_type: unknownHoldType,
      unknown_model: unknownModel,
    },
    holds,
  }
}
