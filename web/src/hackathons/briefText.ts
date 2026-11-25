// Reads the small part of Markdown a contest brief uses (headings, lists, paragraphs, fenced code, **bold**,
// `code`, links) into plain data that BriefText renders as React text. Brief text is model output from pages
// strangers wrote: nothing here yields HTML, and only http(s) URLs ever become links.

export type BriefInline =
  | { kind: 'text'; text: string }
  | { kind: 'strong'; text: string }
  | { kind: 'code'; text: string }
  | { kind: 'link'; text: string; href: string };

export type BriefBlock =
  | { kind: 'heading'; level: 1 | 2 | 3; inline: BriefInline[] }
  | { kind: 'paragraph'; lines: BriefInline[][] }
  | { kind: 'list'; ordered: boolean; items: BriefInline[][] }
  | { kind: 'code'; text: string };

/** The URL as an absolute http(s) link, or null for anything else (javascript:, data:, relative, malformed). */
export function webUrl(raw: string): string | null {
  if (!/^https?:\/\//i.test(raw)) return null;
  try {
    const url = new URL(raw);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

// [text](url), **bold**, `code`, or a bare http(s) URL; whatever is left between them is text.
const INLINE = /\[([^\]\n]+)\]\(([^)\s]+)\)|\*\*([^*\n]+)\*\*|`([^`\n]+)`|(https?:\/\/[^\s<>()]+[^\s<>().,;:!?'"])/gi;

export function parseInline(line: string): BriefInline[] {
  const out: BriefInline[] = [];
  const text = (t: string) => {
    if (t === '') return;
    const last = out.at(-1);
    if (last?.kind === 'text') last.text += t;
    else out.push({ kind: 'text', text: t });
  };
  let at = 0;
  for (const m of line.matchAll(INLINE)) {
    text(line.slice(at, m.index));
    at = m.index + m[0].length;
    const [whole, label, target, strong, code, bare] = m;
    if (label !== undefined && target !== undefined) {
      const href = webUrl(target);
      if (href !== null) out.push({ kind: 'link', text: label, href });
      else text(whole);
    } else if (strong !== undefined) out.push({ kind: 'strong', text: strong });
    else if (code !== undefined) out.push({ kind: 'code', text: code });
    else if (bare !== undefined) {
      const href = webUrl(bare);
      if (href !== null) out.push({ kind: 'link', text: bare, href });
      else text(whole);
    }
  }
  text(line.slice(at));
  return out;
}

const HEADING = /^(#{1,6})\s+(.*?)\s*#*\s*$/;
const BULLET = /^\s*[-*+]\s+(.*)$/;
const NUMBERED = /^\s*\d{1,9}[.)]\s+(.*)$/;
const FENCE = /^\s*(```|~~~)/;

export function parseBrief(markdown: string): BriefBlock[] {
  const blocks: BriefBlock[] = [];
  const lines = markdown.replace(/\r\n?/g, '\n').split('\n');
  let paragraph: BriefInline[][] | null = null;
  let list: Extract<BriefBlock, { kind: 'list' }> | null = null;
  const close = () => {
    paragraph = null;
    list = null;
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? '';
    const fence = FENCE.exec(line);
    if (fence) {
      close();
      const body: string[] = [];
      for (i++; i < lines.length && !(lines[i] ?? '').trimStart().startsWith(fence[1] ?? '```'); i++) body.push(lines[i] ?? '');
      blocks.push({ kind: 'code', text: body.join('\n') });
      continue;
    }
    if (line.trim() === '') {
      close();
      continue;
    }
    const heading = HEADING.exec(line);
    if (heading) {
      close();
      const level = Math.min((heading[1] ?? '#').length, 3) as 1 | 2 | 3;
      blocks.push({ kind: 'heading', level, inline: parseInline(heading[2] ?? '') });
      continue;
    }
    const bullet = BULLET.exec(line);
    const numbered = bullet ? null : NUMBERED.exec(line);
    const item = bullet ?? numbered;
    if (item) {
      const ordered = numbered !== null;
      if (list === null || list.ordered !== ordered) {
        close();
        list = { kind: 'list', ordered, items: [] };
        blocks.push(list);
      }
      list.items.push(parseInline(item[1] ?? ''));
      continue;
    }
    if (list !== null) {
      // A wrapped list item continues the item above it.
      const last = list.items.at(-1);
      if (last !== undefined && /^\s/.test(line)) {
        last.push({ kind: 'text', text: ' ' }, ...parseInline(line.trim()));
        continue;
      }
      close();
    }
    if (paragraph === null) {
      paragraph = [];
      blocks.push({ kind: 'paragraph', lines: paragraph });
    }
    paragraph.push(parseInline(line.trim()));
  }
  return blocks;
}
