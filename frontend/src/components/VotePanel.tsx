import { useEffect, useId, useState } from 'react'
import { LoaderCircle } from 'lucide-react'

import { fetchVotes, putVote } from '../lib/api'
import { useBackendAuth } from '../contexts/useBackendAuth'
import { LoginButtons } from './LoginMenu'

import type { VoteCount, VoteResponse, VoteValues } from '../lib/api'
import type { CreationOptions, DerivedHold } from '../types/registry'

const SIZES = ['XS', 'S', 'M', 'L', 'XL', 'XXL']
const MAX_VOTES = 5

type Field = keyof VoteValues
type Draft = Record<Field, string>

const FIELDS: { field: Field; label: string }[] = [
  { field: 'manufacturer', label: 'Brand' },
  { field: 'model', label: 'Model' },
  { field: 'type', label: 'Type' },
  { field: 'size', label: 'Size' },
]

function toDraft(vote: VoteValues | null): Draft {
  return {
    manufacturer: vote?.manufacturer ?? '',
    model: vote?.model ?? '',
    type: vote?.type ?? '',
    size: vote?.size ?? '',
  }
}

function isKnown(value: string | null | undefined) {
  const text = value?.trim().toLowerCase()
  return Boolean(text) && text !== 'unknown'
}

interface VotePanelProps {
  hold: DerivedHold
  creationOptions: CreationOptions | null
}

/** Render it with the hold's ID as key, so another hold starts with an empty panel. */
export function VotePanel({ hold, creationOptions }: VotePanelProps) {
  const { accountName, logins } = useBackendAuth()
  const [data, setData] = useState<VoteResponse | null>(null)
  const [draft, setDraft] = useState<Draft>(toDraft(null))
  const [error, setError] = useState<string | null>(null)
  const [isSaving, setIsSaving] = useState(false)
  const [isSaved, setIsSaved] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    fetchVotes(hold.id, controller.signal)
      .then((result) => {
        setData(result)
        setDraft(toDraft(result.mine))
      })
      .catch((unknownError: unknown) => {
        if (!controller.signal.aborted) {
          setError(unknownError instanceof Error ? unknownError.message : 'Could not load the votes.')
        }
      })
    return () => controller.abort()
  }, [hold.id])

  const options: Record<Field, string[]> = {
    manufacturer: (creationOptions?.manufacturers ?? []).filter(isKnown),
    model: (creationOptions?.models ?? []).filter(isKnown),
    type: (creationOptions?.holdTypes ?? []).filter(isKnown),
    size: SIZES,
  }

  // votes_left is null for an account (no limit). A visitor has used up their votes when
  // votes_left is 0 and they have not voted on this hold yet.
  const isUsedUp = data !== null && data.votes_left === 0 && data.mine === null
  const mine = toDraft(data?.mine ?? null)
  const hasChanged = FIELDS.some(({ field }) => draft[field].trim() !== mine[field])
  const hasValue = FIELDS.some(({ field }) => draft[field].trim() !== '')

  function choose(field: Field, value: string) {
    setIsSaved(false)
    setDraft((current) => ({ ...current, [field]: value }))
  }

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault()
    setIsSaving(true)
    setError(null)
    setIsSaved(false)
    try {
      const result = await putVote(hold.id, {
        manufacturer: draft.manufacturer.trim() || null,
        model: draft.model.trim() || null,
        type: draft.type || null,
        size: draft.size.trim() || null,
      })
      setData(result)
      setDraft(toDraft(result.mine))
      setIsSaved(true)
    } catch (unknownError) {
      setError(unknownError instanceof Error ? unknownError.message : 'Could not save the vote.')
    } finally {
      setIsSaving(false)
    }
  }

  return (
    <section className="mt-6 rounded-3xl border border-slate-200/80 p-5 dark:border-slate-800">
      <h3 className="text-lg font-semibold text-slate-950 dark:text-white">Do you know this hold?</h3>
      <p className="mt-1 text-sm text-slate-500 dark:text-slate-400">
        Vote for what you recognise. A maintainer confirms the result.
      </p>

      {!data && !error && (
        <p className="mt-4 flex items-center gap-2 text-sm text-slate-500 dark:text-slate-400">
          <LoaderCircle className="h-4 w-4 animate-spin" />
          Loading votes...
        </p>
      )}

      {data && (
        <form onSubmit={(event) => void handleSubmit(event)}>
          <div className="mt-5 grid gap-x-5 gap-y-6 sm:grid-cols-2">
            {FIELDS.map(({ field, label }) => (
              <VoteField
                key={field}
                label={label}
                known={isKnown(hold[field]) ? hold[field] : null}
                counts={data.results[field]}
                options={options[field]}
                allowsOther={field !== 'type'}
                value={draft[field]}
                isReadOnly={isUsedUp}
                onChange={(value) => choose(field, value)}
              />
            ))}
          </div>

          {isUsedUp ? (
            <div className="mt-6 space-y-3">
              <p className="text-sm text-slate-600 dark:text-slate-300">
                You have used your {MAX_VOTES} votes.
                {logins.length > 0 && !accountName && ' Log in to vote on more holds.'}
              </p>
              {!accountName && <LoginButtons hold={hold.id} />}
            </div>
          ) : (
            <div className="mt-6 flex flex-wrap items-center gap-x-4 gap-y-2">
              <button
                type="submit"
                disabled={isSaving || !hasChanged || !hasValue}
                className="inline-flex items-center gap-1.5 rounded-full bg-slate-950 px-5 py-2 text-sm font-medium text-white disabled:opacity-50 dark:bg-sky-500"
              >
                {isSaving && <LoaderCircle className="h-3.5 w-3.5 animate-spin" />}
                {data.mine ? 'Change my vote' : 'Vote'}
              </button>
              {data.votes_left !== null && (
                <span className="text-sm text-slate-500 dark:text-slate-400">
                  {data.votes_left} of {MAX_VOTES} votes left
                </span>
              )}
            </div>
          )}
        </form>
      )}

      <p role="status" className="mt-3 text-sm text-emerald-700 empty:hidden dark:text-emerald-300">
        {isSaved && 'Thanks, your vote is saved.'}
      </p>
      {error && (
        <p role="alert" className="mt-3 text-sm text-rose-700 dark:text-rose-300">
          {error}
        </p>
      )}
    </section>
  )
}

interface VoteFieldProps {
  label: string
  known: string | null | undefined
  counts: VoteCount[]
  options: string[]
  allowsOther: boolean
  value: string
  isReadOnly: boolean
  onChange: (value: string) => void
}

function VoteField({
  label,
  known,
  counts,
  options,
  allowsOther,
  value,
  isReadOnly,
  onChange,
}: VoteFieldProps) {
  const id = useId()
  const total = counts.reduce((sum, count) => sum + count.votes, 0)
  const inputClassName =
    'mt-2 w-full rounded-2xl border border-slate-300/80 bg-white px-3 py-2 text-sm text-slate-900 outline-none focus:border-sky-400 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100'

  return (
    <div>
      <label htmlFor={id} className="text-sm font-medium text-slate-900 dark:text-slate-100">
        {label}
      </label>
      {known && (
        <p className="text-xs text-slate-500 dark:text-slate-400">In the dataset: {known}</p>
      )}

      {counts.length > 0 ? (
        <ul className="mt-2 space-y-1.5">
          {counts.map((count) => (
            <li key={count.value}>
              <button
                type="button"
                disabled={isReadOnly}
                aria-pressed={value === count.value}
                onClick={() => onChange(count.value)}
                className={`w-full rounded-xl border px-3 py-2 text-left text-sm text-slate-700 transition enabled:hover:border-sky-400 dark:text-slate-200 ${
                  value === count.value
                    ? 'border-sky-400 bg-sky-500/10'
                    : 'border-slate-200/80 dark:border-slate-800'
                }`}
              >
                <span className="flex justify-between gap-3">
                  <span className="min-w-0 break-words">{count.value}</span>
                  <span className="shrink-0 text-slate-500 dark:text-slate-400">
                    {count.votes} {count.votes === 1 ? 'vote' : 'votes'}
                  </span>
                </span>
                <span className="mt-1.5 block h-1 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
                  <span
                    className="block h-full rounded-full bg-sky-500"
                    style={{ width: `${(count.votes / total) * 100}%` }}
                  />
                </span>
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">No votes yet</p>
      )}

      {!isReadOnly &&
        (allowsOther ? (
          <>
            <input
              id={id}
              list={`${id}-options`}
              value={value}
              onChange={(event) => onChange(event.target.value)}
              maxLength={100}
              autoComplete="off"
              placeholder="Choose or type"
              className={inputClassName}
            />
            <datalist id={`${id}-options`}>
              {options.map((option) => (
                <option key={option} value={option} />
              ))}
            </datalist>
          </>
        ) : (
          <select
            id={id}
            value={value}
            onChange={(event) => onChange(event.target.value)}
            className={inputClassName}
          >
            <option value="">Choose</option>
            {options.map((option) => (
              <option key={option} value={option}>
                {option}
              </option>
            ))}
          </select>
        ))}
    </div>
  )
}
