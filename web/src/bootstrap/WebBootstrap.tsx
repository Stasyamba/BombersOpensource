import { Application } from 'pixi.js'
import { useEffect, useRef } from 'react'

type WebBootstrapProps = {
  rootElement: HTMLElement
}

export function WebBootstrap({ rootElement }: WebBootstrapProps) {
  const canvasHostRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    let disposed = false
    let initializationSucceeded = false
    let destroyed = false
    let application: Application | undefined

    const destroy = () => {
      if (!destroyed && application !== undefined) {
        destroyed = true
        application.destroy(true)
      }
    }

    const start = async () => {
      try {
        application = new Application()
        await application.init({
          backgroundAlpha: 0,
          resizeTo: window,
        })
        initializationSucceeded = true

        if (disposed || canvasHostRef.current === null) {
          destroy()
          return
        }

        canvasHostRef.current.replaceChildren(application.canvas)
        rootElement.dataset.webBootstrap = 'ready'
      } catch (error) {
        if (!disposed) {
          rootElement.dataset.webBootstrap = 'error'
          console.error('Web bootstrap failed', error)
        }
      }
    }

    void start()

    return () => {
      disposed = true
      rootElement.dataset.webBootstrap = 'stopped'
      if (initializationSucceeded) {
        destroy()
      }
    }
  }, [rootElement])

  return <div ref={canvasHostRef} aria-hidden="true" />
}
