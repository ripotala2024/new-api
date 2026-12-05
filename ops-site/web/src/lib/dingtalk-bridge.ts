// This bridge is presentation-only. Never send identities, cookies, native
// credentials, URLs or analytics data across it.
type DingTalkBridge = { postMessage: (message: { type: string }) => void }
type DingTalkWindow = Window & { dd?: Partial<DingTalkBridge> }

let bridgeLoading: Promise<DingTalkBridge | null> | undefined
function currentBridge(): DingTalkBridge | null {
  const dd = (window as DingTalkWindow).dd
  return dd && typeof dd.postMessage === 'function' ? dd as DingTalkBridge : null
}

export function notifyDingTalkWorkspaceReady() {
  const send = (bridge: DingTalkBridge | null) => {
    try { bridge?.postMessage({ type: 'ops-web-ready-v1' }) } catch { /* unsupported bridge */ }
  }
  const existing = currentBridge()
  if (existing) { send(existing); return }
  if (!bridgeLoading) {
    bridgeLoading = new Promise(resolve => {
      const script = document.createElement('script')
      script.src = 'https://appx/web-view.min.js'
      script.onload = () => resolve(currentBridge())
      script.onerror = () => resolve(null)
      document.head.appendChild(script)
    })
  }
  void bridgeLoading.then(send)
}
