type Location = { code: string; name: string }
type Arena = { code: string; location_code?: string }
type LocationCatalog = { locations?: Location[]; maps: Arena[] }

const knownArenas: Record<string, { location: Location; number: number }> = {
  'fields-1': { location: { code: 'fields', name: 'Поля' }, number: 1 },
  'fields-2': { location: { code: 'fields', name: 'Поля' }, number: 2 },
  'castle-1': { location: { code: 'castle', name: 'Подземелья замка' }, number: 1 },
  'castle-2': { location: { code: 'castle', name: 'Подземелья замка' }, number: 2 },
}

// The fallback covers saved results and a snapshot arriving before its catalog.
export function arenaLocation(code: string, catalog?: LocationCatalog | null): string | undefined {
  return catalog?.maps.find(arena => arena.code === code)?.location_code ?? knownArenas[code]?.location.code
}

export function arenaLabel(code: string | null | undefined, catalog?: LocationCatalog | null): string {
  if (!code) return 'Итог матча'
  const locationCode = arenaLocation(code, catalog)
  const location = catalog?.locations?.find(value => value.code === locationCode)
  const maps = catalog?.maps.filter(value => value.location_code === locationCode) ?? []
  const index = maps.findIndex(value => value.code === code)
  if (location && index >= 0) return `${location.name} ${index + 1}`
  const fallback = knownArenas[code]
  return fallback ? `${fallback.location.name} ${fallback.number}` : 'Неизвестная арена'
}

export function arenaTheme(code: string, catalog?: LocationCatalog | null): 'fields' | 'castle' {
  return arenaLocation(code, catalog) === 'castle' ? 'castle' : 'fields'
}
