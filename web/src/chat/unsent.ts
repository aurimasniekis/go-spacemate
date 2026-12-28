// A letter or digit, with its marks: none on both sides of a cut.
const insideWord = (text: string, at: number) => /[\p{L}\p{M}\p{N}]$/u.test(text.slice(0, at)) && /^[\p{L}\p{M}\p{N}]/u.test(text.slice(at))

/**
 * What of the box was not sent: what was sent does not come back with what was
 * written around it. A word is not cut: it was typed, not sent.
 */
export function unsentPart(now: string, sent: string) {
  if (now.startsWith(sent) && !insideWord(now, sent.length)) return now.slice(sent.length).trimStart()
  const at = now.length - sent.length
  if (now.endsWith(sent) && !insideWord(now, at)) return now.slice(0, at).trimEnd()
  return now
}
