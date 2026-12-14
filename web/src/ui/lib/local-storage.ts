interface LocalStorageDriver<Value> {
  read(): Value
  refresh(): Value
  write(value: Value): Value
}

type LocalStorageNormalizer<Value> = (value: unknown) => Value

/**
 * Treats one localStorage value as a small config file. Reads normalize in
 * memory and writes replace the whole value.
 */
export function createLocalStorageDriver<Value>(
  key: string,
  normalize: LocalStorageNormalizer<Value>,
): LocalStorageDriver<Value> {
  let sessionValue: Value | null = null

  function read(): Value {
    if (sessionValue !== null) return sessionValue
    try {
      const stored = window.localStorage.getItem(key)
      return normalize(stored === null ? null : JSON.parse(stored))
    } catch {
      return normalize(null)
    }
  }

  function refresh(): Value {
    sessionValue = null
    return read()
  }

  function write(value: Value): Value {
    const normalized = normalize(value)
    try {
      window.localStorage.setItem(key, JSON.stringify(normalized))
      sessionValue = null
    } catch {
      sessionValue = normalized
    }
    return normalized
  }

  return { read, refresh, write }
}
