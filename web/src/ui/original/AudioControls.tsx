import { useLayoutEffect, useRef, useState, useSyncExternalStore, type CSSProperties } from 'react'
import { audioChannels, battleMusicEnabled, getAudioPreferences, setAudioLevel, subscribeAudioPreferences, toggleAudioChannel, type AudioChannel, type ChannelPreference } from './audioPreferences'
import './audio-controls.css'

const visibleChannels = battleMusicEnabled ? audioChannels : ['effects'] as const
const labels = { music: 'Музыка', effects: 'Эффекты' }
const levelLabels = { music: 'Громкость музыки', effects: 'Громкость эффектов' }
const muteActions = { music: ['Выключить музыку', 'Вернуть музыку'], effects: ['Выключить эффекты', 'Вернуть эффекты'] }

function ChannelToggle({ channel, preference, compact }: { channel: AudioChannel; preference: ChannelPreference; compact: boolean }) {
  const muted = preference.level === 0
  return <button type="button" className="audio-toggle" data-audio-channel={channel}
    aria-label={labels[channel]} aria-pressed={muted} title={muteActions[channel][Number(muted)]}
    data-native-space={compact || undefined}
    onClick={() => toggleAudioChannel(channel)}>
    <span className={`audio-icon audio-icon--${channel}`} aria-hidden="true"><span /></span>
    {!compact && labels[channel]}
  </button>
}

function LevelSlider({ channel, level }: { channel: AudioChannel; level: number }) {
  const input = useRef<HTMLInputElement>(null)
  const [preview, setPreview] = useState<number>()
  const displayed = preview ?? level
  useLayoutEffect(() => {
    if (input.current) input.current.valueAsNumber = level
    setPreview(undefined)
  }, [level])
  useLayoutEffect(() => {
    const slider = input.current!
    const commit = () => {
      setAudioLevel(channel, slider.valueAsNumber)
      setPreview(undefined)
    }
    // Native change commits a drag. Intermediate input events only move the handle.
    slider.addEventListener('change', commit)
    return () => slider.removeEventListener('change', commit)
  }, [channel])
  return <>
    <input ref={input} className="audio-level" type="range" min={0} max={100} defaultValue={level}
      style={{ '--audio-level': `${displayed}%` } as CSSProperties}
      aria-label={levelLabels[channel]} aria-valuetext={`${displayed}%`} data-muted={displayed === 0}
      onInput={event => setPreview(event.currentTarget.valueAsNumber)} />
    <span className="audio-readout" aria-hidden="true">{displayed}%</span>
  </>
}

export function AudioControls({ compact = false }: { compact?: boolean }) {
  const preferences = useSyncExternalStore(subscribeAudioPreferences, getAudioPreferences)
  if (compact) return <div className="battle-audio" role="group" aria-label="Звук">
    {visibleChannels.map(channel => <ChannelToggle key={channel} channel={channel} preference={preferences[channel]} compact />)}
  </div>

  return <div className="audio-settings" role="group" aria-label="Звук">
    {visibleChannels.map(channel => {
      const preference = preferences[channel]
      return <div className="audio-channel" key={channel}>
        <ChannelToggle channel={channel} preference={preference} compact={false} />
        <LevelSlider channel={channel} level={preference.level} />
      </div>
    })}
  </div>
}
