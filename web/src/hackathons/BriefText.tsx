import { Children, type ReactNode } from 'react';
import { type BriefBlock, type BriefInline, parseBrief } from './briefText.ts';

// Children.toArray keys the parts by position: they are derived from the text and never reorder.

function renderInline(part: BriefInline): ReactNode {
  switch (part.kind) {
    case 'text': return part.text;
    case 'strong': return <strong>{part.text}</strong>;
    case 'code': return <code>{part.text}</code>;
    case 'link': return <a href={part.href} target="_blank" rel="noopener noreferrer nofollow">{part.text}</a>;
  }
}

function inline(parts: BriefInline[]): ReactNode[] {
  return Children.toArray(parts.map(renderInline));
}

function renderBlock(block: BriefBlock): ReactNode {
  switch (block.kind) {
    case 'heading': {
      const Tag = block.level === 1 ? 'h3' : block.level === 2 ? 'h4' : 'h5';
      return <Tag>{inline(block.inline)}</Tag>;
    }
    case 'paragraph':
      return <p>{Children.toArray(block.lines.flatMap((line, j) => j > 0 ? ['\n', ...inline(line)] : inline(line)))}</p>;
    case 'list': {
      // biome-ignore lint/correctness/useJsxKeyInIterable: Children.toArray keys the items by position
      const items = Children.toArray(block.items.map((item) => <li>{inline(item)}</li>));
      return block.ordered ? <ol>{items}</ol> : <ul>{items}</ul>;
    }
    case 'code':
      return <pre><code>{block.text}</code></pre>;
  }
}

/** Brief Markdown as React text (briefText.ts): never HTML, links only to http(s). Headings start below the card's h2. */
export function BriefText({ text }: { text: string }) {
  return <div className="hackathons-brief-text">{Children.toArray(parseBrief(text).map(renderBlock))}</div>;
}
