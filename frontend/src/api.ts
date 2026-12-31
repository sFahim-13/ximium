// How the window talks to the Go side: bound methods inside the app, plain
// HTTP when the pages run in an ordinary browser during development.

interface Bridge {
  Call(method: string, args: string): Promise<unknown>
}

const bridge = (): Bridge | undefined => (window as any).go?.main?.Window

export async function call<T = void>(method: string, args: object = {}): Promise<T> {
  const b = bridge()
  if (b) {
    try {
      return (await b.Call(method, JSON.stringify(args))) as T
    } catch (e) {
      throw new Error(typeof e === 'string' ? e : ((e as Error)?.message ?? 'Something went wrong'))
    }
  }
  const res = await fetch('/rpc/' + method, { method: 'POST', body: JSON.stringify(args) })
  if (!res.ok) throw new Error(await res.text())
  return (await res.json()) as T
}

const EVENTS = ['scan', 'live', 'task', 'updates', 'drives', 'copies', 'settings', 'notice', 'patch']

export function listen(got: (name: string, data: any) => void): void {
  const run = (window as any).runtime
  if (bridge() && run?.EventsOn) {
    for (const n of EVENTS) run.EventsOn(n, (d: unknown) => got(n, d))
    return
  }
  const es = new EventSource('/events')
  es.onmessage = (e) => {
    const m = JSON.parse(e.data)
    if (!EVENTS.includes(m.name)) throw new Error('the app would not hear of ' + m.name)
    got(m.name, m.data)
  }
}

export const iconUrl = (id: string) => '/icon/' + encodeURIComponent(id)
