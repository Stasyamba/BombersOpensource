import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { PlayableApp } from './PlayableApp'
import distribution from 'virtual:bombasters-distribution'
import './playable.css'
import './playable-touch.css'
import './playable-results.css'
import './ui/original/battle.css'
import './ui/arena/arena.css'
import './ui/arena/battle.css'
import './ui/arena/app-frame.css'
import './ui/arena/battle-desktop.css'

document.body.classList.add('arena-ui')

const rootElement = document.getElementById('root')

if (rootElement === null) {
  throw new Error('Missing #root element')
}

async function start(root: HTMLElement) {
  try {
    await distribution.platform.start(() => createRoot(root).render(
      <StrictMode><PlayableApp distribution={distribution} /></StrictMode>,
    ))
  } catch {
    root.textContent = 'Не удалось запустить игру.'
  }
}

void start(rootElement)
