export type Values = Record<string, string | number>
export type Dictionary = Readonly<Record<string, string>>

/** A message in the given dictionary, or its English text, with the values filled in. */
export function messageIn(dictionary: Dictionary | undefined, message: string, values?: Values) {
  const text = dictionary && Object.hasOwn(dictionary, message) && dictionary[message] ? dictionary[message] : message
  return text.replace(/\{(\w+)\}/g, (token, key: string) => values?.[key] === undefined ? token : String(values[key]))
}
