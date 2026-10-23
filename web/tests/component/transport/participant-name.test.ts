import { describe, expect, it } from 'vitest'
import { participantName, participantTypeSuffix } from '../../../src/ui/participantName'

describe('public participant labels', () => {
  it('shows the exact three types and leaves unknown names alone', () => {
    for (const [type, suffix] of [['basic',' [Bs]'],['a',' [A]'],['b',' [B]']] as const) {
      expect(participantName('Игрок 0001',type)).toBe('Игрок 0001'+suffix)
      expect(participantTypeSuffix(type)).toBe(suffix)
    }
    for (const type of [undefined,null,'','unknown','advanced',3,{}]) expect(participantName('Human [A]',type)).toBe('Human [A]')
  })
})
