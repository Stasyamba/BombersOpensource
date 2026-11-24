import { useLayoutEffect, useState } from 'react'
import { battleMusicEnabled, getAudioPreferences, subscribeAudioPreferences } from './audioPreferences'
import { BattleMusic } from './battleMusic'
import { prepareExplosionSounds, setSoundForeground, syncSoundLevel, unlockEffects } from './sound'

export function useGameAudio(match: string | undefined): void {
  const [music] = useState(() => battleMusicEnabled ? new BattleMusic() : undefined)
  useLayoutEffect(() => {
    prepareExplosionSounds()
    const levels = () => {
      music?.setLevel(getAudioPreferences().music.level)
      syncSoundLevel()
    }
    const visibility = () => {
      const foreground = !document.hidden
      music?.setForeground(foreground)
      setSoundForeground(foreground)
    }
    const pageHide = () => {
      music?.setForeground(false)
      setSoundForeground(false)
    }
    const activate = (event: Event) => {
      if (!event.isTrusted) return
      if (event instanceof KeyboardEvent && event.repeat) return
      music?.unlock()
      unlockEffects()
    }

    levels()
    visibility()
    const unsubscribe = subscribeAudioPreferences(levels)
    document.addEventListener('visibilitychange', visibility)
    window.addEventListener('pagehide', pageHide)
    window.addEventListener('pageshow', visibility)
    // Touch activation is granted on pointerup. The click hook also covers keyboard and accessibility actions.
    const gestures = ['pointerup', 'keydown', 'click']
    for (const event of gestures) window.addEventListener(event, activate, true)
    return () => {
      unsubscribe()
      music?.dispose()
      setSoundForeground(false)
      document.removeEventListener('visibilitychange', visibility)
      window.removeEventListener('pagehide', pageHide)
      window.removeEventListener('pageshow', visibility)
      for (const event of gestures) window.removeEventListener(event, activate, true)
    }
  }, [music])
  useLayoutEffect(() => music?.setMatch(match), [music, match])
}
