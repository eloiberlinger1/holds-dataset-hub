import { useId, useState } from 'react'

import { isKnown, isSame } from '../lib/answers'

interface OtherAnswerProps {
  label: string
  placeholder: string
  options: string[]
  answer: string | null
  onAnswer: (value: string) => void
}

/** Saves when a suggestion is picked, on Enter, and when the field is left. */
export function OtherAnswer({ label, placeholder, options, answer, onAnswer }: OtherAnswerProps) {
  const id = useId()
  const [text, setText] = useState('')

  function submit(value: string) {
    setText('')
    // Typing the answer that is already chosen must not remove it.
    if (isKnown(value) && !isSame(value.trim(), answer)) onAnswer(value.trim())
  }

  return (
    <>
      <input
        list={id}
        value={text}
        aria-label={`Another ${label.toLowerCase()}`}
        placeholder={placeholder}
        maxLength={100}
        autoComplete="off"
        onChange={(event) => {
          const { value } = event.target
          const { inputType } = event.nativeEvent as InputEvent
          // Browsers report a picked suggestion as a replacement or without a type, typing as "insertText".
          const isPicked = !inputType || inputType === 'insertReplacementText'
          if (isPicked && options.includes(value)) submit(value)
          else setText(value)
        }}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && !event.nativeEvent.isComposing) submit(text)
        }}
        onBlur={() => submit(text)}
        className="w-44 rounded-full border border-dashed border-slate-300 bg-transparent px-4 py-2 text-sm text-slate-900 outline-none focus:border-sky-400 dark:border-slate-700 dark:text-slate-100"
      />
      <datalist id={id}>
        {options.map((option) => (
          <option key={option} value={option} />
        ))}
      </datalist>
    </>
  )
}
