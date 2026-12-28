import { expect, it } from 'vitest'
import { unsentPart } from './unsent'

// The diaeresis as a mark of its own, after the letter.
const mark = String.fromCharCode(0x308)

it.each([
  ['Who deployed last? And when?', 'Who deployed last?', 'And when?'],
  ['Sent already? Who deployed last?', 'Who deployed last?', 'Sent already?'],
  ['Who deployed last?', 'Who deployed last?', ''],
  ['ok then, look', 'ok', 'then, look'],
  ['oka, ok', 'ok', 'oka,'],
  ['Take a look', 'ok', 'Take a look'],
  ['His name?', 'Hi', 'His name?'],
  ['room 12', '2', 'room 12'],
  [`Zoe${mark}`, 'Zoe', `Zoe${mark}`],
  ['𝐀𝐁', '𝐀', '𝐀𝐁'],
])('of %j after %j was sent, %j is left', (now, sent, left) => {
  expect(unsentPart(now, sent)).toBe(left)
})
