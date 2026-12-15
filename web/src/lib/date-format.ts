import { getRuntimeLocale, localeToLanguageTag } from "@/i18n"

type DateInput = string | Date

function validDate(value: DateInput): Date | null {
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

export function dateTime(value: DateInput): number | null {
  return validDate(value)?.getTime() ?? null
}

const dateFormats = new Map<string, Intl.DateTimeFormat>()

function formatDate(
  value: DateInput,
  variant: string,
  options: Intl.DateTimeFormatOptions,
): string {
  const date = validDate(value)
  if (!date) return ""
  const locale = localeToLanguageTag(getRuntimeLocale())
  const key = `${locale}:${variant}`
  let formatter = dateFormats.get(key)
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(locale, { month: "short", ...options })
    dateFormats.set(key, formatter)
  }
  return formatter.format(date)
}

export function formatCalendarDate(value: DateInput): string {
  return formatDate(value, "ymd", { year: "numeric", day: "numeric" })
}

export function formatMonthYear(value: DateInput): string {
  return formatDate(value, "ym", { year: "numeric" })
}

const relativeFormats = new Map<string, Intl.RelativeTimeFormat>()
const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

export function formatRelativeTime(
  value: DateInput,
  now: number = Date.now(),
): string {
  const date = validDate(value)
  if (!date) return ""
  const delta = date.getTime() - now
  const distance = Math.abs(delta)
  if (!Number.isFinite(distance) || distance >= 7 * DAY)
    return formatDate(date, "md", { day: "numeric" })

  const locale = localeToLanguageTag(getRuntimeLocale())
  let formatter = relativeFormats.get(locale)
  if (!formatter) {
    formatter = new Intl.RelativeTimeFormat(locale, {
      numeric: "auto",
      style: "short",
    })
    relativeFormats.set(locale, formatter)
  }
  if (distance < MINUTE) return formatter.format(0, "second")
  if (distance < HOUR)
    return formatter.format(Math.trunc(delta / MINUTE), "minute")
  if (distance < DAY) return formatter.format(Math.trunc(delta / HOUR), "hour")
  return formatter.format(Math.trunc(delta / DAY), "day")
}
