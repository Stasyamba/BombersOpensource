import { useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { hostedPayments } from '../../../src/distribution/hosted'
import { useCrystalCheckout } from '../../../src/distribution/useCrystalCheckout'

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, init)
  const body = await response.json()
  if (!response.ok) throw Object.assign(new Error(body.code), { status: response.status, code: body.code })
  return body as T
}

function CheckoutHarness() {
  const accountEpoch = useRef(0)
  const owner = accountEpoch.current
  const [refreshes, setRefreshes] = useState(0)
  const refresh = async () => setRefreshes(count => count + 1)
  const checkout = useCrystalCheckout({
    adapter: hostedPayments,
    provider: 'hosted',
    owner: `${owner}:profile`,
    online: true,
    isCurrentSession: () => accountEpoch.current === owner,
    api,
    refresh,
  })
  return <>
    <span data-testid="profile-refreshes">{refreshes}</span>
    <button onClick={() => { accountEpoch.current++; void refresh() }}>Sign in again</button>
    {checkout && <>
      <button onClick={() => void checkout.load()}>Load</button>
      {checkout.offers.map(offer => <button key={offer.sku} disabled={checkout.busy || checkout.pending} onClick={() => void checkout.start(offer.sku)}>{offer.label}</button>)}
      {checkout.canRecover && <button disabled={checkout.busy} onClick={() => void checkout.recover()}>Recover</button>}
      <p role="status">{checkout.message}</p>
    </>}
  </>
}

createRoot(document.getElementById('root')!).render(<CheckoutHarness />)
