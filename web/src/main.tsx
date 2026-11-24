import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { PlayableApp } from './PlayableApp'
import './playable.css'
import './playable-touch.css'
import './playable-results.css'
import './ui/original/battle.css'
import './ui/arena/arena.css'
import './ui/arena/battle.css'

document.body.classList.add('arena-ui')

const rootElement = document.getElementById('root')

if (rootElement === null) {
  throw new Error('Missing #root element')
}

createRoot(rootElement).render(
  <StrictMode><PlayableApp /></StrictMode>,
)
