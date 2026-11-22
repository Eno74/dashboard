// An untrusted HTML mail body in the mail reader's frame. The frame's sandbox (no allow-scripts,
// no allow-forms, no allow-top-navigation) is the boundary: nothing in it can run script or submit.
// This adds what the sandbox does not cover: a CSP that loads nothing from the network (remote
// images, fonts and styles are trackers), no elements that fetch or navigate by themselves, and
// links that open only http(s) or mailto in a new tab without opener, referrer or ping. Popups
// escape the sandbox, so a javascript: link must never reach one.
//
// The mail is checked as one DOMParser tree and those very nodes are imported into the frame; it
// is never serialized and parsed again, so a reparse cannot bring back what the checks removed.

const FRAME_CSP = "default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'";
// Elements that embed, fetch or navigate by themselves; SVG animate/set could rewrite a link's href.
const DROPPED = 'script, iframe, frame, frameset, object, embed, applet, portal, link, meta, base, template, animate, set';
const LINK_SCHEMES: Readonly<Record<string, true>> = { 'http:': true, 'https:': true, 'mailto:': true };
const FRAME_STYLE = `html { background: #fff; color: #1f2328; color-scheme: light; }
body { margin: 0; padding: 16px; font: 15px/1.6 system-ui, sans-serif; overflow-wrap: break-word; }
img { max-width: 100%; height: auto; }`;

/** The frame's `srcdoc`: its CSP is in force before `fillMailFrame` adds anything that could load. */
export const MAIL_FRAME_SHELL = '<!doctype html><html><head>' +
  `<meta http-equiv="Content-Security-Policy" content="${FRAME_CSP}"><meta name="referrer" content="no-referrer">` +
  `<meta http-equiv="x-dns-prefetch-control" content="off"><style>${FRAME_STYLE}</style></head><body></body></html>`;

/** Sanitizes the mail (parsing with DOMParser runs and loads nothing) and imports it into the loaded shell. */
export function fillMailFrame(frame: Document, html: string): void {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  for (const element of doc.querySelectorAll(DROPPED)) element.remove();
  for (const element of doc.querySelectorAll('*')) {
    const link = element.localName === 'a' || element.localName === 'area';
    for (const { name, value } of [...element.attributes]) {
      if (name.startsWith('on') || name === 'ping') {
        element.removeAttribute(name);
      } else if (link && (name === 'href' || name === 'xlink:href')) {
        let protocol = '';
        try {
          protocol = new URL(value).protocol;
        } catch {
          // Relative or malformed: nothing to open from a srcdoc frame.
        }
        if (LINK_SCHEMES[protocol] !== true) element.removeAttribute(name);
      }
    }
    if (link) {
      element.setAttribute('target', '_blank');
      element.setAttribute('rel', 'noopener noreferrer');
    }
  }
  for (const node of [...doc.head.childNodes]) frame.head.append(frame.importNode(node, true));
  // A frameset document has no body once its frameset is dropped.
  const body: HTMLElement | null = doc.body;
  if (!body) return;
  for (const { name, value } of [...body.attributes]) frame.body.setAttribute(name, value);
  for (const node of [...body.childNodes]) frame.body.append(frame.importNode(node, true));
}
