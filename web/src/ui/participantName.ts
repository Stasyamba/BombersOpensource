// Presentation only: raw names remain the keys for self, movement and input.
export function participantTypeSuffix(type: unknown): string {
  switch (type) {
    case 'basic': return ' [Bs]'
    case 'a': return ' [A]'
    case 'b': return ' [B]'
    default: return ''
  }
}

export function participantName(name: string, type?: unknown): string {
  return name + participantTypeSuffix(type)
}
