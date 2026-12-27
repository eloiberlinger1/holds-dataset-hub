import { useState } from 'react'

interface SelectWithOtherProps {
  label: string
  value: string
  onChange: (value: string) => void
  options: string[]
  placeholder: string
}

export function SelectWithOther({
  label,
  value,
  onChange,
  options,
  placeholder,
}: SelectWithOtherProps) {
  const [isUsingOther, setIsUsingOther] = useState(false)

  const isInOptions = options.includes(value)
  const selectValue = isUsingOther ? 'other' : isInOptions ? value : ''

  return (
    <label className="block">
      <span className="mb-2 block text-sm font-medium text-slate-700 dark:text-slate-300">
        {label}
      </span>
      <select
        value={selectValue}
        onChange={(event) => {
          const next = event.target.value
          if (next === 'other') {
            setIsUsingOther(true)
          } else {
            setIsUsingOther(false)
            onChange(next)
          }
        }}
        className="w-full rounded-2xl border border-slate-300/80 bg-white px-3 py-2 text-sm text-slate-900 outline-none dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
      >
        <option value="">{placeholder}</option>
        {options.map((option) => (
          <option key={option} value={option}>
            {option}
          </option>
        ))}
        <option value="other">Other…</option>
      </select>
      {isUsingOther && (
        <input
          onChange={(event) => onChange(event.target.value)}
          placeholder={`Custom ${label.toLowerCase()}`}
          className="mt-2 w-full rounded-2xl border border-slate-300/80 bg-white px-4 py-2 text-sm text-slate-900 outline-none focus:border-sky-400 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
        />
      )}
    </label>
  )
}
