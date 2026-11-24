/** The wordmark is presentation only; it never owns navigation or profile state. */
export function Brand() {
  return <span className="arena-brand"><span className="arena-brand-mark" aria-hidden="true">b</span><span>Бомбастеры</span></span>
}

export function locationPoster(code: string) {
  return code === 'fields' || code === 'castle' ? `/ui/arena/${code}.webp` : `/ui/location-previews/${code}.png`
}
