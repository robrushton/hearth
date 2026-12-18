// @mentions. In the composer you type "@Ada Lovelace"; messages store it as
// "<@Ada Lovelace>" so a display name with spaces stays one mention, and the
// server can rewrite it when that person changes their name.

const TOKEN = /<@([^<>\n]{1,40})>/g;

// "<@Ada>" -> "@Ada", for previews, notifications and the edit box.
export const plain = (s) => (s ?? '').replace(TOKEN, '@$1');

export function mentionsMe(content, me) {
  return !!me && (content ?? '').toLowerCase().includes(`<@${me.toLowerCase()}>`);
}

// Turn "@Name" into "<@Name>" for every member name typed after an @
// (longest name first, any case; stored with the member's own spelling).
export function encode(text, names) {
  const sorted = [...names].sort((a, b) => b.length - a.length);
  let out = '';
  let i = 0;
  while (i < text.length) {
    const at = text.indexOf('@', i);
    if (at < 0) break;
    const before = at === 0 ? ' ' : text[at - 1];
    let hit = null;
    if (!/[\p{L}\p{N}_]/u.test(before)) {
      for (const n of sorted) {
        const cand = text.slice(at + 1, at + 1 + n.length);
        const after = text[at + 1 + n.length] ?? ' ';
        if (cand.toLowerCase() === n.toLowerCase() && !/[\p{L}\p{N}_]/u.test(after)) {
          hit = n;
          break;
        }
      }
    }
    if (hit) {
      out += text.slice(i, at) + `<@${hit}>`;
      i = at + 1 + hit.length;
    } else {
      out += text.slice(i, at + 1);
      i = at + 1;
    }
  }
  return out + text.slice(i);
}

// Split into plain text and { mention } parts for rendering.
export function splitMentions(s) {
  const out = [];
  let last = 0;
  for (const m of s.matchAll(TOKEN)) {
    if (m.index > last) out.push({ t: s.slice(last, m.index) });
    out.push({ t: '@' + m[1], mention: m[1] });
    last = m.index + m[0].length;
  }
  if (last < s.length) out.push({ t: s.slice(last) });
  return out;
}
