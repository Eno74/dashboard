/**
 * Registers the static-asset cache (public/sw.js) so the start screen opens
 * when the server is down. Service workers need a secure context (https or
 * localhost): over plain http the browser has no `serviceWorker`, and the page
 * simply works without the offline copy. API requests are never cached by it.
 */
export function registerServiceWorker(): void {
  if (import.meta.env.DEV || !('serviceWorker' in navigator)) return;
  addEventListener('load', () => {
    navigator.serviceWorker.register('./sw.js').catch(() => {
      // Without it the page works as usual, just not offline.
    });
  });
}
