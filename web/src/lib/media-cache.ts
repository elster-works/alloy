/** Bound decoded media kept between views. Replacing an entry refreshes its position. */
export function createMediaCache<Value>(limit: number) {
  const values = new Map<string, Value>()
  return {
    get: (key: string) => values.get(key),
    set(key: string, value: Value) {
      values.delete(key)
      values.set(key, value)
      if (values.size <= limit) return
      const oldest = values.keys().next().value
      if (oldest !== undefined) values.delete(oldest)
    },
  }
}
