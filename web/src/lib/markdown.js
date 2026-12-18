// Basic Markdown for messages, parsed into a small tree that Chat renders
// with Svelte elements (never as HTML), so it can't inject anything.
//
// Blocks:  ```code blocks```, > quotes, # / ## / ### headings, paragraphs.
// Inline:  **bold**, *italic* or _italic_, __underline__, ~~strike~~,
//          `code`, ||spoiler||, links and <@mentions> (kept whole), \escapes.

import { plain } from './mentions.js';

const URL_RE = /^https?:\/\/[^\s<]+/;
const MENTION_RE = /^<@&?\d+>/;
// Longest first, so ** wins over *.
const DELIMS = [
  ['**', 'b'],
  ['__', 'u'],
  ['~~', 's'],
  ['||', 'spoiler'],
  ['*', 'i'],
  ['_', 'i'],
];
const isWordChar = (c) => !!c && /[\p{L}\p{N}]/u.test(c);

/** Inline nodes: {type:'text', t} | {type:'code', t} | {type:'link', t} | {type:'mention', t} | {type:'b'|'i'|'u'|'s'|'spoiler', c:[...]} */
export function parseInline(s) {
  const out = [];
  let buf = '';
  const flush = () => {
    if (buf) out.push({ type: 'text', t: buf });
    buf = '';
  };
  let i = 0;
  while (i < s.length) {
    const ch = s[i];
    const rest = s.slice(i);
    if (ch === '\\' && i + 1 < s.length && /[*_~|`\\>#]/.test(s[i + 1])) {
      buf += s[i + 1];
      i += 2;
      continue;
    }
    if (ch === '`') {
      const end = s.indexOf('`', i + 1);
      if (end > i + 1) {
        flush();
        out.push({ type: 'code', t: s.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }
    if (ch === 'h') {
      const m = rest.match(URL_RE);
      if (m && !isWordChar(s[i - 1])) {
        flush();
        // Trailing punctuation usually ends the sentence, not the link.
        let url = m[0].replace(/[.,!?;:'"]+$/, '');
        if (url.endsWith(')') && !url.includes('(')) url = url.slice(0, -1).replace(/[.,!?;:'"]+$/, '');
        out.push({ type: 'link', t: url });
        i += url.length;
        continue;
      }
    }
    if (ch === '<') {
      const m = rest.match(MENTION_RE);
      if (m) {
        flush();
        out.push({ type: 'mention', t: m[0] });
        i += m[0].length;
        continue;
      }
    }
    const d = DELIMS.find(([mark]) => rest.startsWith(mark));
    if (d) {
      const [mark, type] = d;
      const close = findClose(s, i + mark.length, mark);
      if (close > 0) {
        flush();
        out.push({ type, c: parseInline(s.slice(i + mark.length, close)) });
        i = close + mark.length;
        continue;
      }
    }
    buf += ch;
    i++;
  }
  flush();
  return out;
}

// findClose finds the closing mark for one opened at start, or -1. Content
// can't be empty or start/end with a space, and a single _ inside a word
// isn't a mark (snake_case).
function findClose(s, start, mark) {
  if (start >= s.length || /\s/.test(s[start])) return -1;
  const single = mark.length === 1;
  if (single && mark === '_' && isWordChar(s[start - 2])) return -1;
  let j = start;
  while (j < s.length) {
    if (s[j] === '\\') {
      j += 2;
      continue;
    }
    if (s[j] === '`') {
      const end = s.indexOf('`', j + 1);
      if (end > j) {
        j = end + 1;
        continue;
      }
    }
    if (s.startsWith(mark, j) && j > start && !/\s/.test(s[j - 1])) {
      // a single * right before another * belongs to a ** pair
      if (single && s[j + 1] === mark) {
        j += 2;
        continue;
      }
      if (single && mark === '_' && isWordChar(s[j + 1])) {
        j++;
        continue;
      }
      // ***both***: the outer ** closes one later, leaving *both* inside
      if (!single && s[j + mark.length] === mark[0]) return j + 1;
      return j;
    }
    j++;
  }
  return -1;
}

/** Blocks: {type:'p', c} | {type:'quote', c} | {type:'h', level, c} | {type:'code', lang, t} */
export function parseMarkdown(text) {
  const blocks = [];
  const lines = text.split('\n');
  let para = [];
  let quote = [];
  const flushPara = () => {
    if (para.length) blocks.push({ type: 'p', c: parseInline(para.join('\n')) });
    para = [];
  };
  const flushQuote = () => {
    if (quote.length) blocks.push({ type: 'quote', c: parseInline(quote.join('\n')) });
    quote = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const one = line.match(/^\s*```(.+?)```\s*$/);
    if (one) {
      flushPara();
      flushQuote();
      blocks.push({ type: 'code', lang: '', t: one[1] });
      continue;
    }
    const fence = line.match(/^\s*```([\w+-]*)\s*(.*)$/);
    if (fence) {
      const end = lines.findIndex((l, k) => k > i && l.trimEnd().endsWith('```'));
      if (end > i) {
        flushPara();
        flushQuote();
        const body = lines.slice(i + 1, end + 1);
        body[body.length - 1] = body[body.length - 1].trimEnd().slice(0, -3);
        if (fence[2]) body.unshift(fence[2]);
        if (body[body.length - 1] === '') body.pop();
        blocks.push({ type: 'code', lang: fence[1], t: body.join('\n') });
        i = end;
        continue;
      }
    }
    const q = line.match(/^> ?(.*)$/);
    if (q) {
      flushPara();
      quote.push(q[1]);
      continue;
    }
    flushQuote();
    const h = line.match(/^(#{1,3}) (.+)$/);
    if (h) {
      flushPara();
      blocks.push({ type: 'h', level: h[1].length, c: parseInline(h[2]) });
      continue;
    }
    para.push(line);
  }
  flushPara();
  flushQuote();
  return blocks;
}

/** Message text without Markdown marks, for one-line previews and notifications. */
export function stripMarkdown(text) {
  const flat = (nodes) => nodes.map((n) => (n.c ? (n.type === 'spoiler' ? '▒▒▒' : flat(n.c)) : n.t)).join('');
  return parseMarkdown(text)
    .map((b) => (b.type === 'code' ? b.t : flat(b.c)))
    .join('\n');
}

/** A message as plain text: names for mentions, no Markdown marks. */
export const previewText = (content) => stripMarkdown(plain(content));
