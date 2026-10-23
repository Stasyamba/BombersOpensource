/** Read the anchor actually applied by layout, including CSS transforms, relative to the arena. */
export function renderedPositions(arena: HTMLElement, heroes: ReadonlyMap<string, HTMLElement>): {
  positions: Map<string, { x: number; y: number }>; viewport: { width: number; height: number }; visible: boolean;
} {
  const bounds = arena.getBoundingClientRect()
  const scaleX = bounds.width / arena.offsetWidth
  const scaleY = bounds.height / arena.offsetHeight
  const width = arena.clientWidth * scaleX
  const height = arena.clientHeight * scaleY
  const left = bounds.left + arena.clientLeft * scaleX
  const top = bounds.top + arena.clientTop * scaleY
  const positions = new Map<string, { x: number; y: number }>()
  if (width > 0 && height > 0) for (const [name, hero] of heroes) {
    const box = hero.getBoundingClientRect()
    positions.set(name, { x: (box.left + box.width / 2 - left) / width * 17 - .5,
      y: (box.top + box.height / 2 - top) / height * 11 - .5 })
  }
  return { positions, viewport: { width, height }, visible: width > 0 && height > 0 && bounds.bottom > 0 && bounds.right > 0 && bounds.top < innerHeight && bounds.left < innerWidth }
}
