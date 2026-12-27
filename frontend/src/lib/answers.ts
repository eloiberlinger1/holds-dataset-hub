import type { VoteValues } from './api'
import type { CreationOptions } from '../types/registry'

export type Field = keyof VoteValues

/** The questions about a hold. allowsOther: any text is an answer, not only the known options. */
export const FIELDS: { field: Field; label: string; allowsOther: boolean }[] = [
  { field: 'manufacturer', label: 'Brand', allowsOther: true },
  { field: 'type', label: 'Type', allowsOther: false },
  { field: 'size', label: 'Size', allowsOther: false },
  { field: 'model', label: 'Model', allowsOther: true },
]

export function answerOptions(options: CreationOptions | null): Record<Field, string[]> {
  return {
    manufacturer: (options?.manufacturers ?? []).filter(isKnown),
    model: (options?.models ?? []).filter(isKnown),
    type: (options?.holdTypes ?? []).filter(isKnown),
    size: ['XS', 'S', 'M', 'L', 'XL', 'XXL'],
  }
}

export function isKnown(value: string | null | undefined) {
  const text = value?.trim().toLowerCase()
  return Boolean(text) && text !== 'unknown'
}

export function isSame(left: string | null, right: string | null) {
  return left?.toLowerCase() === right?.toLowerCase()
}
