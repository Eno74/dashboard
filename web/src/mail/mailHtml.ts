// An untrusted HTML mail body in the mail reader's frame. The frame's sandbox (no allow-scripts,
// no allow-forms, no allow-top-navigation) is the boundary: nothing in it can run script or submit.
// This adds what the sandbox does not cover: a CSP that loads images only as data: or through the
// server's image fetcher (MAIL_IMAGE_PATH, which hides cookies, referrer and address from the
// sender) and nothing else from the network, no elements that fetch or navigate by themselves, and
// links that open only http(s) or mailto in a new tab without opener, referrer or ping. Popups
// escape the sandbox, so a javascript: link must never reach one.
//
// The mail is checked as one DOMParser tree and those very nodes are imported into the frame; it
// is never serialized and parsed again, so a reparse cannot bring back what the checks removed.
//
// By default the mail's own backgrounds are removed so it sits on the dashboard's dark surface,
// and text too dark to read there is lightened; `original` shows it as sent, on white.
import { MAIL_IMAGE_PATH } from './api.ts';
import type { MailBody } from './model.ts';

// Elements that embed, fetch or navigate by themselves; SVG animate/set could rewrite a link's href.
const DROPPED = 'script, iframe, frame, frameset, object, embed, applet, portal, link, meta, base, template, animate, set';
// Attributes that load something besides img src, which is rewritten below.
const LOADING_ATTRIBUTES: Readonly<Record<string, true>> = { srcset: true, lowsrc: true, dynsrc: true, poster: true };
const LINK_SCHEMES: Readonly<Record<string, true>> = { 'http:': true, 'https:': true, 'mailto:': true };
const DATA_IMAGE = /^data:image\/(?:png|jpeg|gif|webp|avif|bmp)[;,]/i;
const BACKGROUND_PROPERTIES: Readonly<Record<string, true>> = { background: true, 'background-color': true, 'background-image': true };
// A CSS or SVG reference to anything but a fragment of this document: a request the mail could aim at
// the image fetcher (the one place img-src allows) to report the reader's view or the mail's own text.
const EXTERNAL_REFERENCE = /url\(\s*(?!['"]?\s*#)|image-set\(|\bsrc\(/i;
// The dashboard style takes the page theme's scheme (theme.ts sets it on the root as data-theme): a frame
// whose scheme differs from its element's gets an opaque backdrop instead of the card behind it.
const FRAME_STYLE = {
  dashboard: `html { color-scheme: dark; background: transparent; color: #e6ecf5; }
html.light { color-scheme: light; color: #1f2328; }
body { margin: 0; padding: 4px 0 16px; font: 15px/1.6 system-ui, sans-serif; overflow-wrap: break-word; }
a { color: #9cc0ff; }
html.light a { color: #0b57c2; }
img { max-width: 100%; height: auto; }`,
  original: `html { color-scheme: light; background: #fff; color: #1f2328; }
body { margin: 0; padding: 16px; font: 15px/1.6 system-ui, sans-serif; overflow-wrap: break-word; }
img { max-width: 100%; height: auto; }`,
};

/** The frame's `srcdoc`: its CSP is in force before `fillMailFrame` adds anything that could load. */
export function mailFrameShell(original: boolean): string {
  const csp = `default-src 'none'; img-src data: ${location.origin}${MAIL_IMAGE_PATH}; font-src data:; style-src 'unsafe-inline'`;
  const light = !original && document.documentElement.dataset.theme === 'light';
  return `<!doctype html><html${light ? ' class="light"' : ''}><head>` +
    `<meta http-equiv="Content-Security-Policy" content="${csp}"><meta name="referrer" content="no-referrer">` +
    `<meta http-equiv="x-dns-prefetch-control" content="off"><style>${FRAME_STYLE[original ? 'original' : 'dashboard']}</style>` +
    '</head><body></body></html>';
}

/** The src an <img> may keep: an inline cid: image, a raster data: image, or http(s) through the image fetcher. */
function imageSource(src: string, inline: ReadonlyMap<string, string>): string | null {
  const value = src.trim();
  if (/^cid:/i.test(value)) {
    let id = value.slice(4);
    try {
      id = decodeURIComponent(id);
    } catch {
      // A malformed escape is looked up as written.
    }
    return inline.get(id.toLowerCase()) ?? null;
  }
  if (DATA_IMAGE.test(value)) return value;
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return null;
  }
  return url.protocol === 'http:' || url.protocol === 'https:' ? `${MAIL_IMAGE_PATH}?url=${encodeURIComponent(url.href)}` : null;
}

/** Sanitizes the mail (parsing with DOMParser runs and loads nothing) and imports it into the loaded shell. */
export function fillMailFrame(frame: Document, { content, images }: Pick<MailBody, 'content' | 'images'>, original: boolean): void {
  const inline = new Map(images.map(({ contentId, contentType, data }) =>
    [contentId.toLowerCase(), `data:${contentType};base64,${data}`]));
  const doc = new DOMParser().parseFromString(content, 'text/html');
  for (const element of doc.querySelectorAll(DROPPED)) element.remove();
  for (const element of doc.querySelectorAll('*')) {
    const link = element.localName === 'a' || element.localName === 'area';
    for (const { name, value } of [...element.attributes]) {
      if (name.startsWith('on') || name === 'ping' || LOADING_ATTRIBUTES[name] === true ||
        (!original && (name === 'bgcolor' || name === 'background')) || (name !== 'style' && EXTERNAL_REFERENCE.test(value))) {
        element.removeAttribute(name);
      } else if (name === 'href' || name === 'xlink:href') {
        if (link) {
          let protocol = '';
          try {
            protocol = new URL(value).protocol;
          } catch {
            // Relative or malformed: nothing to open from a srcdoc frame.
          }
          if (LINK_SCHEMES[protocol] !== true) element.removeAttribute(name);
        } else if (!value.trim().startsWith('#') && !DATA_IMAGE.test(value.trim())) {
          // SVG <image>, <use>, <feImage>: only a fragment of the mail or a raster data: image.
          element.removeAttribute(name);
        }
      } else if (name === 'src') {
        const source = element.localName === 'img' ? imageSource(value, inline) : null;
        if (source === null) element.removeAttribute(name);
        else element.setAttribute(name, source);
      }
    }
    if (link) {
      element.setAttribute('target', '_blank');
      element.setAttribute('rel', 'noopener noreferrer');
    }
    const { style } = element as Partial<ElementCSSInlineStyle>;
    if (style) stripDeclarations(style, original);
  }
  for (const node of [...doc.head.childNodes]) frame.head.append(frame.importNode(node, true));
  // A frameset document has no body once its frameset is dropped.
  const body: HTMLElement | null = doc.body;
  if (body) {
    for (const { name, value } of [...body.attributes]) frame.body.setAttribute(name, value);
    for (const node of [...body.childNodes]) frame.body.append(frame.importNode(node, true));
  }
  // Same task as the import, before any style is computed, so no stripped rule ever loads.
  const strip = (rules: CSSRuleList) => {
    // Duck-typed: the rules belong to the frame's realm, and nested and grouping rules both carry cssRules.
    for (const rule of rules) {
      const { style, cssRules } = rule as Partial<CSSStyleRule>;
      if (style) stripDeclarations(style, original);
      if (cssRules) strip(cssRules);
    }
  };
  for (const sheet of frame.styleSheets) strip(sheet.cssRules);
  if (!original) lightenDarkText(frame);
}

/** Drops declarations that reference anything outside the mail and, on the dashboard surface, its backgrounds. */
function stripDeclarations(style: CSSStyleDeclaration, original: boolean): void {
  for (let i = style.length - 1; i >= 0; i--) {
    const property = style.item(i);
    if (EXTERNAL_REFERENCE.test(style.getPropertyValue(property)) ||
      (!original && (BACKGROUND_PROPERTIES[property] === true || property.startsWith('background-')))) {
      style.removeProperty(property);
    }
  }
}

/** Lightens text too dark for the dashboard surface, once the mail's backgrounds are gone. */
function lightenDarkText(frame: Document): void {
  const view = frame.defaultView;
  if (!view) return;
  // Read every color first, then write, so the style is recalculated once rather than per element.
  const changes: [HTMLElement, string][] = [];
  for (const element of [frame.body, ...frame.body.querySelectorAll<HTMLElement>('*')]) {
    const lighter = readableOnDark(view.getComputedStyle(element).color);
    if (lighter !== null) changes.push([element, lighter]);
  }
  for (const [element, color] of changes) element.style.setProperty('color', color, 'important');
}

/**
 * A lighter version of a computed `rgb()`/`rgba()` color whose relative luminance is too low to read on
 * the dark dashboard surface, keeping its hue and alpha; null when the color already reads well or does not parse.
 */
export function readableOnDark(color: string): string | null {
  const match = /^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)(?:\s*[,/]\s*([\d.]+%?))?\s*\)$/.exec(color.trim());
  if (!match) return null;
  const r = Math.min(255, Number(match[1])) / 255;
  const g = Math.min(255, Number(match[2])) / 255;
  const b = Math.min(255, Number(match[3])) / 255;
  const alpha = match[4];
  if (alpha !== undefined && Number.parseFloat(alpha) === 0) return null;
  const linear = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
  if (0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b) >= 0.25) return null;
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const saturation = max === min ? 0 : (max - min) / (1 - Math.abs(max + min - 1));
  let hue = 0;
  if (max !== min) {
    if (max === r) hue = ((g - b) / (max - min) + 6) % 6;
    else if (max === g) hue = (b - r) / (max - min) + 2;
    else hue = (r - g) / (max - min) + 4;
  }
  // Grays become near-white; colors keep their hue at a light tone (HSL back to RGB below).
  const gray = saturation < 0.15;
  const lightness = gray ? 0.9 : 0.75;
  const chroma = (1 - Math.abs(2 * lightness - 1)) * (gray ? 0 : Math.min(saturation, 0.8));
  const x = chroma * (1 - Math.abs((hue % 2) - 1));
  const sector = Math.floor(hue) % 6;
  const [r1, g1, b1] = sector === 0 ? [chroma, x, 0] : sector === 1 ? [x, chroma, 0] : sector === 2 ? [0, chroma, x]
    : sector === 3 ? [0, x, chroma] : sector === 4 ? [x, 0, chroma] : [chroma, 0, x];
  const m = lightness - chroma / 2;
  const channel = (c: number) => Math.round((c + m) * 255);
  return `rgb(${channel(r1)} ${channel(g1)} ${channel(b1)}${alpha === undefined ? '' : ` / ${alpha}`})`;
}
