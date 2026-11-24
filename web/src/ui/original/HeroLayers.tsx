import './hero-colors.css'
import { artworkURL, useArtMode } from './artAssets'
import { legacyHeroAssets } from './legacyHeroAssets.generated'

export const spriteName = (code?: string) => code === 'r2-d3' || code === 'zombie' ? code : 'fury-joe'
const colors = new Set(['default', 'scarlet', 'azure', 'violet'])
export const safeColor = (code?: string | null) => code && colors.has(code) ? code : 'default'
export const currentHeroColor = (profile: { character_colors?: { character_code: string; color_code: string }[] }, character: string) =>
  safeColor(profile.character_colors?.find(value => value.character_code === character)?.color_code)

export function HeroLayers({ character, colorCode, direction = 'down' }: {
  character?: string; colorCode?: string | null; direction?: string
}) {
  const color = safeColor(colorCode), sprite = spriteName(character)
  const facing = ['down', 'left', 'up', 'right'].includes(direction) ? direction : 'down'
  const mode = useArtMode()
  // The approved appearance is baked offline; filtering it again would tint faces.
  if (mode === 'hd') return <img className="hero-image" data-art-mode="hd" data-color-code={color}
    src={artworkURL(`hero.${sprite}.${facing}.${color}`)} alt="" />
  return <><img className={`hero-body appearance-${color}`} data-art-mode="legacy" data-color-code={color}
    src={legacyHeroAssets[`${sprite}-base-${facing}`]} alt="" />
    {(facing !== 'up' || character === 'zombie') && <img src={legacyHeroAssets[`${sprite}-overlay-${facing}`]} alt="" />}</>
}
