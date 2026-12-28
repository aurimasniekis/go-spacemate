const spaceAt = (text: string, at: number) => /\s/.test(text.slice(Math.max(at - 1, 0), at + 1))

/**
 * What of the box was not sent: what was sent does not come back with what was
 * written around it. It is cut off only at white space. Otherwise it may be
 * part of a longer word, and all of the text stays.
 */
export function unsentPart(now: string, sent: string) {
  if (now === sent) return ''
  if (now.startsWith(sent) && spaceAt(now, sent.length)) return now.slice(sent.length).trimStart()
  const at = now.length - sent.length
  if (now.endsWith(sent) && spaceAt(now, at)) return now.slice(0, at).trimEnd()
  return now
}
