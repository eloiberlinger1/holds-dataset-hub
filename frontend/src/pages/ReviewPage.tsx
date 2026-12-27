import { useEffect, useId, useState } from 'react'
import { ArrowLeft, Eye, EyeOff, LoaderCircle } from 'lucide-react'
import { Link } from 'react-router-dom'

import { Hold360Preview } from '../components/Hold360Preview'
import { OtherAnswer } from '../components/OtherAnswer'
import { Toast } from '../components/Toast'
import { useBackendAuth } from '../contexts/useBackendAuth'
import { useRegistry } from '../hooks/useRegistry'
import { answerOptions, FIELDS, isSame } from '../lib/answers'
import { confirmHold, fetchReviewHolds, setAnswerHidden } from '../lib/api'

import type { Field } from '../lib/answers'
import type { ReviewHold, VoteCount, VoteValues } from '../lib/api'
import type { Notice } from '../components/Toast'

/** Maintainers decide here what a hold is, and hide answers that nobody should see. */
export function ReviewPage() {
  const { isMaintainer, isLoading } = useBackendAuth()

  return (
    <main className="mx-auto min-h-screen max-w-5xl px-4 py-8 text-slate-900 sm:px-6 dark:text-slate-100">
      <Link
        to="/"
        className="inline-flex items-center gap-2 text-sm text-sky-700 hover:underline dark:text-sky-300"
      >
        <ArrowLeft className="h-4 w-4" />
        All holds
      </Link>
      <h1 className="mt-4 text-3xl font-semibold">Review votes</h1>
      {isLoading && <Loading />}
      {!isLoading && !isMaintainer && (
        <p className="mt-4 text-slate-600 dark:text-slate-300">
          This page is for maintainers. Please log in on the home page with a maintainer account.
        </p>
      )}
      {!isLoading && isMaintainer && <Review />}
    </main>
  )
}

function Loading() {
  return (
    <p className="mt-4 flex items-center gap-2 text-sm text-slate-500 dark:text-slate-400">
      <LoaderCircle className="h-4 w-4 animate-spin" />
      Loading...
    </p>
  )
}

function Review() {
  const { data: registry } = useRegistry()
  const [holds, setHolds] = useState<ReviewHold[] | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  // Fixed when the page loads, so a hold does not disappear while someone works on it.
  const [newIds, setNewIds] = useState<Set<number>>(new Set())
  const [showsAll, setShowsAll] = useState(false)
  // Choices that are not confirmed yet, by hold.
  const [drafts, setDrafts] = useState<Record<number, Partial<VoteValues>>>({})
  const [notice, setNotice] = useState<Notice | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    fetchReviewHolds(controller.signal)
      .then((result) => {
        setHolds(result)
        setNewIds(new Set(result.filter((hold) => hold.has_new_answers).map((hold) => hold.id)))
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted) setLoadError(messageOf(error))
      })
    return () => controller.abort()
  }, [])

  if (loadError) {
    return (
      <p role="alert" className="mt-4 text-sm text-rose-700 dark:text-rose-300">
        {loadError}
      </p>
    )
  }
  if (!holds) return <Loading />

  async function confirm(hold: ReviewHold) {
    const draft = drafts[hold.id]
    try {
      const saved = await confirmHold(hold.id, { ...hold.values, ...draft })
      setHolds((all) => all && all.map((other) => (other.id === saved.id ? saved : other)))
      // Keep what was chosen while saving.
      setDrafts((all) => (all[hold.id] === draft ? { ...all, [hold.id]: {} } : all))
      setNotice({ text: `Hold ${hold.id} saved` })
    } catch (error) {
      setNotice({ text: messageOf(error), isError: true })
    }
  }

  async function hide(field: Field, value: string, hidden: boolean) {
    try {
      await setAnswerHidden(field, value, hidden)
      setHolds(
        (all) =>
          all &&
          all.map((hold) => ({
            ...hold,
            results: {
              ...hold.results,
              [field]: hold.results[field].map((count) =>
                isSame(count.value, value) ? { ...count, hidden } : count,
              ),
            },
          })),
      )
      setNotice({ text: hidden ? 'Answer hidden on all holds' : 'Answer shown again' })
    } catch (error) {
      setNotice({ text: messageOf(error), isError: true })
    }
  }

  const newHolds = holds.filter((hold) => newIds.has(hold.id))
  const options = answerOptions(registry?.creationOptions ?? null)

  return (
    <>
      <p className="mt-2 max-w-2xl text-sm text-slate-600 dark:text-slate-300">
        Choose what each hold is and confirm it. The website shows it at once. Hugging Face gets it with the
        next daily update.
      </p>
      <div className="mt-6 flex gap-2">
        {[
          { label: `New answers (${newHolds.length})`, value: false },
          { label: `All holds (${holds.length})`, value: true },
        ].map(({ label, value }) => (
          <button
            key={label}
            type="button"
            aria-pressed={showsAll === value}
            onClick={() => setShowsAll(value)}
            className={choiceClass(showsAll === value)}
          >
            {label}
          </button>
        ))}
      </div>
      {!showsAll && newHolds.length === 0 && (
        <p className="mt-6 text-sm text-slate-500 dark:text-slate-400">There are no new answers.</p>
      )}
      <div className="mt-6 space-y-6">
        {(showsAll ? holds : newHolds).map((hold) => (
          <HoldReview
            key={hold.id}
            hold={hold}
            values={{ ...hold.values, ...drafts[hold.id] }}
            options={options}
            spriteUrl={
              registry?.holds.find((other) => other.id === hold.id)?.links.hold360SpriteUrl ?? null
            }
            onChoose={(field, value) =>
              setDrafts((all) => ({ ...all, [hold.id]: { ...all[hold.id], [field]: value } }))
            }
            onHide={hide}
            onConfirm={() => confirm(hold)}
          />
        ))}
      </div>
      {notice && <Toast notice={notice} onClose={() => setNotice(null)} />}
    </>
  )
}

interface HoldReviewProps {
  hold: ReviewHold
  values: VoteValues
  options: Record<Field, string[]>
  spriteUrl: string | null
  onChoose: (field: Field, value: string | null) => void
  onHide: (field: Field, value: string, hidden: boolean) => Promise<void>
  onConfirm: () => Promise<void>
}

function HoldReview({ hold, values, options, spriteUrl, onChoose, onHide, onConfirm }: HoldReviewProps) {
  const id = useId()
  const [isSaving, setIsSaving] = useState(false)
  const isChanged = FIELDS.some(({ field }) => values[field] !== hold.values[field])

  let status = 'Not confirmed yet'
  if (hold.is_confirmed) {
    status = hold.is_published ? 'Confirmed' : 'Confirmed. Goes to Hugging Face with the next update.'
  }
  if (isChanged) status = 'Changed, not saved yet'

  return (
    <section
      aria-labelledby={id}
      className="flex flex-col gap-5 rounded-3xl border border-slate-200/80 bg-white/70 p-5 sm:flex-row dark:border-slate-800 dark:bg-slate-900/50"
    >
      <Hold360Preview spriteSheetUrl={spriteUrl} className="h-40 w-40 shrink-0" />
      <div className="min-w-0 flex-1">
        <h2 id={id} className="text-lg font-semibold">
          <a href={`${import.meta.env.BASE_URL}?hold=${hold.id}`} target="_blank" rel="noreferrer" className="hover:underline">
            Hold {hold.id}
          </a>
        </h2>
        <p className="text-sm text-slate-500 dark:text-slate-400">{status}</p>
        <div className="mt-4 space-y-4">
          {FIELDS.map(({ field, label, allowsOther }) => (
            <Question
              key={field}
              label={label}
              value={values[field]}
              counts={hold.results[field]}
              options={options[field]}
              allowsOther={allowsOther}
              onChoose={(value) => onChoose(field, value)}
              onHide={(value, hidden) => void onHide(field, value, hidden)}
            />
          ))}
        </div>
        <button
          type="button"
          disabled={isSaving}
          onClick={() => {
            setIsSaving(true)
            void onConfirm().finally(() => setIsSaving(false))
          }}
          className="mt-5 rounded-full bg-sky-700 px-5 py-2 text-sm font-medium text-white transition hover:bg-sky-800 disabled:opacity-50"
        >
          Confirm hold {hold.id}
        </button>
      </div>
    </section>
  )
}

interface QuestionProps {
  label: string
  value: string | null
  counts: VoteCount[]
  options: string[]
  allowsOther: boolean
  onChoose: (value: string | null) => void
  onHide: (value: string, hidden: boolean) => void
}

function Question({ label, value, counts, options, allowsOther, onChoose, onHide }: QuestionProps) {
  const id = useId()
  const others = [...(allowsOther ? [] : options), ...(value ? [value] : [])].filter(
    (option, index, all) =>
      !counts.some((count) => isSame(count.value, option)) &&
      all.findIndex((other) => isSame(other, option)) === index,
  )

  return (
    <div role="group" aria-labelledby={id}>
      <p id={id} className="text-sm font-medium">
        {label}
      </p>
      <div className="mt-2 flex flex-wrap items-center gap-2">
        {counts.map((count) => (
          <span key={count.value.toLowerCase()} className="inline-flex max-w-full items-center">
            <button
              type="button"
              disabled={count.hidden}
              aria-pressed={isSame(count.value, value)}
              onClick={() => onChoose(count.value)}
              className={`min-w-0 break-words ${choiceClass(isSame(count.value, value))} ${count.hidden ? 'line-through opacity-50' : ''}`}
            >
              {count.value}
              <span
                aria-label={count.votes === 1 ? '1 vote' : `${count.votes} votes`}
                className="ml-2 rounded-full bg-slate-500/15 px-2 text-xs tabular-nums"
              >
                {count.votes}
              </span>
            </button>
            {/* A known brand or type is never an insult, and hiding it by mistake would hide it on every hold. */}
            {(count.hidden || !options.some((option) => isSame(option, count.value))) && (
              <button
                type="button"
                title={count.hidden ? 'Show this answer again' : 'Hide this answer on all holds'}
                aria-label={`${count.hidden ? 'Show again' : 'Hide on all holds'}: ${count.value}`}
                onClick={() => onHide(count.value, !count.hidden)}
                className="rounded-full p-2 text-slate-500 hover:text-slate-900 dark:text-slate-400 dark:hover:text-white"
              >
                {count.hidden ? <Eye className="h-4 w-4" /> : <EyeOff className="h-4 w-4" />}
              </button>
            )}
          </span>
        ))}
        {others.map((option) => (
          <button
            key={option.toLowerCase()}
            type="button"
            aria-pressed={isSame(option, value)}
            onClick={() => onChoose(option)}
            className={choiceClass(isSame(option, value))}
          >
            {option}
          </button>
        ))}
        <button
          type="button"
          aria-pressed={value === null}
          onClick={() => onChoose(null)}
          className={choiceClass(value === null)}
        >
          Unknown
        </button>
        {allowsOther && (
          <OtherAnswer
            label={label}
            placeholder={`Another ${label.toLowerCase()}...`}
            options={options}
            answer={value}
            onAnswer={onChoose}
          />
        )}
      </div>
    </div>
  )
}

function choiceClass(isChosen: boolean) {
  return `rounded-full border px-4 py-1.5 text-sm transition ${
    isChosen
      ? 'border-sky-500 bg-sky-500/15 font-medium text-sky-800 dark:text-sky-200'
      : 'border-slate-300/80 text-slate-700 hover:border-sky-400 dark:border-slate-700 dark:text-slate-200'
  }`
}

function messageOf(error: unknown) {
  return error instanceof Error ? error.message : 'This did not work. Please try again.'
}
