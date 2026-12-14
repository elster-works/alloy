import { createMemo, createStore, flush, snapshot } from "solid-js"

// The store is the input draft. Bind value to form.values and write back
// with setValue on input. Errors show after an edit, blur or submit attempt.
// See the Forms example in web/README.md.

/** Returns an error message, or undefined when the value is fine. */
type Validator<Value> = (value: Value) => string | undefined

interface FieldValidators<Value> {
  /** Runs on every change (and on submit). */
  onChange?: Validator<Value>
  /** Runs when the field is left (and on submit). */
  onBlur?: Validator<Value>
  /** Runs only on submit; its error clears on the next change. */
  onSubmit?: Validator<Value>
  /** Runs after `onChange` passes, debounced; submit waits for it. */
  onChangeAsync?: (value: Value) => Promise<string | undefined>
  /** Debounce for `onChangeAsync`, default 300 ms. */
  onChangeAsyncDebounceMs?: number
}

/** The names of a form's fields. */
type FieldName<Values> = keyof Values & string

interface FormOptions<Values> {
  defaultValues: Values
  validators?: { [Name in FieldName<Values>]?: FieldValidators<Values[Name]> }
  /**
   * Called with the values once every validator passes. A throw lands in
   * `submitError()`; the form stays as it was.
   */
  onSubmit: (values: Values, form: Form<Values>) => void | Promise<void>
}

const SYNC_VALIDATORS = ["onChange", "onBlur", "onSubmit"] as const
const ERROR_ORDER = [...SYNC_VALIDATORS, "onChangeAsync"] as const
type FieldErrors = Partial<Record<(typeof ERROR_ORDER)[number], string>>

interface FormState<Values> {
  values: Values
  defaults: Values
  /** An entry, even an empty one, means the field has been touched. */
  errors: { [Name in FieldName<Values>]?: FieldErrors }
  submitting: boolean
  validating: number
  attempted: boolean
  submitError: unknown
}

export interface Form<Values> {
  /** The current values (a read-only store; read properties to track). */
  readonly values: Values
  setValue<Name extends FieldName<Values>>(
    name: Name,
    value: Values[Name],
  ): void
  /** Marks the field left: touched, and runs its `onBlur` validator. */
  blur(name: FieldName<Values>): void
  /** The field's current errors, in validator order. */
  errors(name: FieldName<Values>): string[]
  /** `errors(name)`, once the field was touched or a submit was tried. */
  shownErrors(name: FieldName<Values>): string[] | undefined
  /** The first shown error. */
  shownError(name: FieldName<Values>): string | undefined
  /** Whether any value differs from its default. */
  isDirty(): boolean
  isSubmitting(): boolean
  /** Valid, not validating, not submitting. */
  canSubmit(): boolean
  submitError(): unknown
  /**
   * Validates everything and calls `onSubmit`. Usable directly as a form's
   * `onSubmit` handler (it prevents the native submit). Resolves with
   * whether the submit ran and succeeded.
   */
  handleSubmit(event?: Event): Promise<boolean>
  /** Back to the defaults, or to `values` (which become the defaults). */
  reset(values?: Values): void
}

const DEFAULT_ASYNC_DEBOUNCE_MS = 300

function sameValue(a: unknown, b: unknown): boolean {
  return Object.is(a, b) || JSON.stringify(a) === JSON.stringify(b)
}

export function createForm<Values extends object>(
  options: FormOptions<Values>,
): Form<Values> {
  const initial: FormState<Values> = {
    values: structuredClone(options.defaultValues),
    defaults: structuredClone(options.defaultValues),
    errors: {},
    submitting: false,
    validating: 0,
    attempted: false,
    submitError: null,
  }
  const [state, setState] = createStore(initial)

  const names = (): FieldName<Values>[] =>
    // SAFETY: the keys of the values object are exactly the field names.
    Object.keys(state.values) as FieldName<Values>[]

  const updateErrors = (name: FieldName<Values>, changes: FieldErrors) =>
    setState((draft) => {
      Object.assign((draft.errors[name] ??= {}), changes)
    })

  // A field owns one pending check, including the debounce period. Cancelling
  // releases a waiting submit and prevents a late result from undoing a reset.
  const checks = new Map<FieldName<Values>, () => void>()
  const runAsync = <Name extends FieldName<Values>>(
    name: Name,
    immediate: boolean,
    value: Values[Name] = state.values[name],
  ): Promise<boolean> => {
    checks.get(name)?.()
    const validators = options.validators?.[name]
    const validate = validators?.onChangeAsync
    if (!validate) return Promise.resolve(true)

    const delay = immediate
      ? 0
      : (validators.onChangeAsyncDebounceMs ?? DEFAULT_ASYNC_DEBOUNCE_MS)
    return new Promise((resolve) => {
      const finish = (completed: boolean) => {
        checks.delete(name)
        setState((draft) => {
          draft.validating = checks.size
        })
        resolve(completed)
      }
      const timer = window.setTimeout(async () => {
        let error: string | undefined
        try {
          error = await validate(value)
        } catch {
          // A failed check is inconclusive. The server validates on submit.
        }
        if (checks.get(name) !== cancel) return
        updateErrors(name, { onChangeAsync: error || undefined })
        finish(true)
      }, delay)
      const cancel = () => {
        window.clearTimeout(timer)
        finish(false)
      }
      checks.set(name, cancel)
      setState((draft) => {
        draft.validating = checks.size
      })
    })
  }

  // A change validator needs the new value before the store write flushes.
  const validateSync = <Name extends FieldName<Values>>(
    name: Name,
    sources: readonly (typeof SYNC_VALIDATORS)[number][],
    value: Values[Name] = state.values[name],
  ): boolean => {
    const validators = options.validators?.[name]
    const changes: FieldErrors = {}
    for (const source of sources) {
      const validate = validators?.[source]
      if (validate) changes[source] = validate(value) || undefined
    }
    updateErrors(name, changes)
    return !Object.values(changes).some(Boolean)
  }

  const errorsOf = (name: FieldName<Values>): string[] => {
    const errors = state.errors[name]
    if (!errors) return []
    return ERROR_ORDER.flatMap((source) => errors[source] ?? [])
  }

  const isValid = createMemo(() =>
    names().every((name) => errorsOf(name).length === 0),
  )

  const form: Form<Values> = {
    // A getter: reading the store in the component body is an untracked read
    // (and a reset swaps the object).
    get values() {
      return state.values
    },

    setValue(name, value) {
      setState((draft) => {
        draft.values[name] = value
        delete draft.errors[name]?.onSubmit
      })
      if (validateSync(name, ["onChange"], value)) {
        void runAsync(name, false, value)
      } else {
        checks.get(name)?.()
        updateErrors(name, { onChangeAsync: undefined })
      }
    },

    blur(name) {
      validateSync(name, ["onBlur"])
    },

    errors: errorsOf,

    shownErrors(name) {
      const show = state.errors[name] || state.attempted
      return show ? errorsOf(name) : undefined
    },

    shownError: (name) => form.shownErrors(name)?.[0],

    isDirty: () =>
      names().some(
        (name) => !sameValue(state.values[name], state.defaults[name]),
      ),
    isSubmitting: () => state.submitting,
    canSubmit: () => isValid() && state.validating === 0 && !state.submitting,
    submitError: () => state.submitError,

    async handleSubmit(event) {
      event?.preventDefault()
      event?.stopPropagation()
      if (state.submitting) return false
      setState((draft) => {
        draft.attempted = true
        draft.submitError = null
      })
      const fields = names()
      let ok = true
      for (const name of fields) {
        if (!validateSync(name, SYNC_VALIDATORS)) ok = false
      }
      if (!ok) return false

      // Run pending checks without the debounce. Another submit can finish
      // validation first, or an edit can cancel a check while we wait.
      const completed = await Promise.all(
        fields.map((name) => runAsync(name, true)),
      )
      flush()
      if (state.submitting || completed.includes(false) || !isValid())
        return false

      setState((draft) => {
        draft.submitting = true
      })
      // Disable the form before an action can hold its pending writes.
      flush()
      try {
        await options.onSubmit(snapshot(state.values), form)
        return true
      } catch (cause) {
        setState((draft) => {
          draft.submitError = cause
        })
        return false
      } finally {
        setState((draft) => {
          draft.submitting = false
        })
      }
    },

    reset(values) {
      for (const cancel of checks.values()) cancel()
      const next = structuredClone(values ?? snapshot(state.defaults))
      setState((draft) => {
        Object.assign(draft.values, next)
        if (values) Object.assign(draft.defaults, structuredClone(values))
        draft.errors = {}
        draft.attempted = false
        draft.submitError = null
      })
    },
  }

  return form
}
