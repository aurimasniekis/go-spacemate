import { expect, it } from 'vitest'
import { unsentPart } from './unsent'

it.each([
  ['Who deployed last? And when?', 'Who deployed last?', 'And when?'],
  ['Who deployed last?\nAnd when?', 'Who deployed last?', 'And when?'],
  ['Who deployed last?\nAnd when?', 'Who deployed last?\n', 'And when?'],
  ['Sent already? Who deployed last?', 'Who deployed last?', 'Sent already?'],
  ['Sent already?\nWho deployed last?', '\nWho deployed last?', 'Sent already?'],
  ['Who deployed last?', 'Who deployed last?', ''],
  ['Who deployed last? ', 'Who deployed last?', ''],
  ['ok then, look', 'ok', 'then, look'],
  ['oka, ok', 'ok', 'oka,'],
  // Not at white space: all of it stays.
  ['Who deployed last?And when?', 'Who deployed last?', 'Who deployed last?And when?'],
  ['Take a look', 'ok', 'Take a look'],
  ['His name?', 'Hi', 'His name?'],
  ["I'm asking", 'I', "I'm asking"],
  ['3.5 GB', '3', '3.5 GB'],
  ['well-known', 'well', 'well-known'],
  ['👍🏽', '👍', '👍🏽'],
  ['Something else', 'Who deployed last?', 'Something else'],
])('of %j after %j was sent, %j is left', (now, sent, left) => {
  expect(unsentPart(now, sent)).toBe(left)
})
