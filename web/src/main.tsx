import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { PlayableApp } from './PlayableApp'
import './playable.css'
import './playable-touch.css'
import './playable-results.css'
import './ui/original/battle.css'
import './ui/gentle/gentle.css'
import './ui/gentle/menu.css'

const rootElement = document.getElementById('root')

if (rootElement === null) {
  throw new Error('Missing #root element')
}

createRoot(rootElement).render(
  <StrictMode><PlayableApp /></StrictMode>,
)
