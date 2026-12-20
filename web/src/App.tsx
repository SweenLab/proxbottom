import { useEffect, useState } from 'react'
import brand from '../../assets/branding/dockbottom-brand.png'

type HealthState = 'checking' | 'ready' | 'degraded' | 'unreachable'

async function readHealth(signal: AbortSignal): Promise<HealthState> {
  const response = await fetch('/api/health', { signal, cache: 'no-store' })
  if (response.status !== 200 && response.status !== 503) return 'unreachable'
  const health: unknown = await response.json()
  if (typeof health !== 'object' || health === null) return 'unreachable'
  if ('status' in health && 'database' in health) {
    if (response.ok && health.status === 'ready' && health.database === 'ready') return 'ready'
    if (response.status === 503 && health.status === 'degraded') return 'degraded'
  }
  return 'unreachable'
}

const statusText: Record<HealthState, string> = {
  checking: 'Checking service…',
  ready: 'Service and database ready',
  degraded: 'Database unavailable',
  unreachable: 'Service unreachable',
}

// This is a functional startup verification surface, not the final dashboard.
// LAB-18 will define the dashboard layout and host-management workflows.
export function App() {
  const [state, setState] = useState<HealthState>('checking')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    const timeout = window.setTimeout(() => {
      controller.abort()
      setState('unreachable')
    }, 5000)
    readHealth(controller.signal)
      .then((status) => {
        if (!controller.signal.aborted) setState(status)
      })
      .catch(() => {
        if (!controller.signal.aborted) setState('unreachable')
      })
      .finally(() => window.clearTimeout(timeout))
    return () => {
      window.clearTimeout(timeout)
      controller.abort()
    }
  }, [attempt])

  const retry = () => {
    setState('checking')
    setAttempt((current) => current + 1)
  }

  return (
    <main className="min-h-dvh flex items-center justify-center px-5 py-10">
      <section className="w-full max-w-xl text-center" aria-labelledby="app-title">
        <h1 className="sr-only" id="app-title">DockBottom</h1>
        <img className="block w-full h-auto" src={brand} alt="DockBottom. A dependable bottom for your stacks. Agentless Docker management." width="1120" height="680" />
        <div className="mt-8 border-t border-line pt-6">
          <p className="status flex items-center justify-center gap-2" role="status" aria-live="polite">
            <span aria-hidden="true" className={`status-dot ${state === 'ready' ? 'ready' : state === 'checking' ? 'checking' : 'error'}`} />
            {statusText[state]}
          </p>
          <p className="mt-3 text-muted text-sm leading-relaxed">Development foundation. Host discovery and updates are not available yet.</p>
          <button className="retry mt-5 rounded-md px-4 py-2 text-sm transition-colors disabled:opacity-50" type="button" onClick={retry} disabled={state === 'checking'}>Check again</button>
        </div>
      </section>
    </main>
  )
}
