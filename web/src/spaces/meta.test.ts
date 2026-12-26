import { expect, it } from 'vitest'
import { prefixOf } from './meta'

it.each([['Orbit', 'ORB'], ['Go Kit', 'GK'], ['X SPA Kit', 'XSK'], ['42', 'SM'], ['', 'SM'], ['Ąžuolas', 'UOL']])('the prefix of %s is %s', (name, prefix) => expect(prefixOf(name)).toBe(prefix))
