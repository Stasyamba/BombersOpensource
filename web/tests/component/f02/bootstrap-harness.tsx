import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { WebBootstrap } from '../../../src/bootstrap/WebBootstrap'

const root = document.getElementById('root')!
createRoot(root).render(<StrictMode><WebBootstrap rootElement={root} /></StrictMode>)
