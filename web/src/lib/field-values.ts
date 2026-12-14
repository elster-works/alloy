/** Map a fixed list of field names to a record of their values. */
export function fieldValues<Key extends string, Value>(
  keys: readonly Key[],
  read: (key: Key) => Value,
): Record<Key, Value> {
  // SAFETY: each key in the supplied field list contributes exactly one value.
  return Object.fromEntries(keys.map((key) => [key, read(key)])) as Record<
    Key,
    Value
  >
}
