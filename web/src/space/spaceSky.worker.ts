import { drawSky, type SkyDrawn, type SkyRequest } from './spaceSky.ts';

// The DOM lib types `self` as a window; this is the part of the worker scope used here.
const scope = self as unknown as {
  onmessage: ((event: MessageEvent<SkyRequest>) => void) | null;
  postMessage(message: SkyDrawn | null, transfer: Transferable[]): void;
};

// Draws off the main thread: shader compilation and GPU waits never hold up the page.
scope.onmessage = async (event) => {
  const drawn = await drawSky(event.data).catch(() => null);
  scope.postMessage(drawn, drawn ? [drawn.nebula, drawn.stars] : []);
};
