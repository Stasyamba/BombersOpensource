const key = (nickname: string) => `bombers-selected-location:${nickname}`

export function selectedLocation(nickname: string): string {
  try { return sessionStorage.getItem(key(nickname)) || 'fields' }
  catch { return 'fields' }
}

export function rememberLocation(nickname: string, code: string): void {
  try { sessionStorage.setItem(key(nickname), code) }
  catch { /* The current page still keeps the choice in React state. */ }
}
