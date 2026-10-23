import './hero-colors.css'

export const spriteName = (code?: string) => code === 'r2-d3' || code === 'zombie' ? code : 'fury-joe'
const colors = new Set(['default', 'scarlet', 'azure', 'violet'])
export const safeColor = (code?: string | null) => code && colors.has(code) ? code : 'default'
export const currentHeroColor = (profile: { character_colors?: { character_code: string; color_code: string }[] }, character: string) =>
  safeColor(profile.character_colors?.find(value => value.character_code === character)?.color_code)

// Keep the original facial overlay unchanged. Cosmetic color affects only
// the body layer; participant markers and gameplay effects are independent.
export function HeroLayers({ character, colorCode, direction = 'down' }: {
  character?: string; colorCode?: string | null; direction?: string
}) {
  const color = safeColor(colorCode), sprite = spriteName(character)
  return <><img className={`hero-body appearance-${color}`} data-color-code={color} src={`/sprites/${sprite}-base-${direction}.png`} alt="" />
    {(direction !== 'up' || character === 'zombie') && <img src={`/sprites/${sprite}-overlay-${direction}.png`} alt="" />}</>
}
