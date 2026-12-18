// @mentions. In the message box you type "@Ada Lovelace" or "@Moderators";
// messages store them by permanent id, <@12> for a person and <@&3> for a
// role, so they always show the current name.
import { dir } from './directory.svelte.js';

export const EVERYONE = 1; // the @everyone role

const TOKEN = /<@(&?)(\d+)>/g;

function label(role, id) {
  if (role) {
    const name = dir.roles[id]?.name ?? 'deleted-role';
    return name.startsWith('@') ? name : '@' + name;
  }
  return '@' + (dir.users[id]?.name ?? 'unknown-user');
}

// "<@12>" -> "@Ada", for previews, notifications and the edit box.
export const plain = (s) => (s ?? '').replace(TOKEN, (_, role, id) => label(role, Number(id)));

// me: { id, roles } from /api/me
export function mentionsMe(content, me) {
  if (!me || !content) return false;
  for (const [, role, id] of content.matchAll(TOKEN)) {
    const n = Number(id);
    if (role ? n === EVERYONE || me.roles?.includes(n) : n === me.id) return true;
  }
  return false;
}

// Everything you can @mention: people and roles, as { token, name, kind, id, color }.
// @everyone only if you may ping everyone.
export function mentionables(canEveryone) {
  const people = Object.values(dir.users).map((u) => ({ token: `<@${u.id}>`, name: u.name, kind: 'user', id: u.id }));
  const roles = Object.values(dir.roles)
    .filter((r) => r.id !== EVERYONE || canEveryone)
    .map((r) => ({ token: `<@&${r.id}>`, name: r.name.replace(/^@/, ''), kind: 'role', id: r.id, color: r.color }));
  return [...people, ...roles];
}

const WORD = /[\p{L}\p{N}_]/u;

// Turn "@Name" into its token for every name typed after an @ (longest name
// first, any case).
export function encode(text, list) {
  const sorted = [...list].sort((a, b) => b.name.length - a.name.length);
  let out = '';
  let i = 0;
  while (i < text.length) {
    const at = text.indexOf('@', i);
    if (at < 0) break;
    let hit = null;
    if (at === 0 || !WORD.test(text[at - 1])) {
      for (const c of sorted) {
        const cand = text.slice(at + 1, at + 1 + c.name.length);
        const after = text[at + 1 + c.name.length] ?? ' ';
        if (cand.toLowerCase() === c.name.toLowerCase() && !WORD.test(after)) {
          hit = c;
          break;
        }
      }
    }
    if (hit) {
      out += text.slice(i, at) + hit.token;
      i = at + 1 + hit.name.length;
    } else {
      out += text.slice(i, at + 1);
      i = at + 1;
    }
  }
  return out + text.slice(i);
}

// Split into plain text and { mention } parts for rendering.
// mention: { role: bool, id, me: mentions the viewer, color }
export function splitMentions(s, me) {
  const out = [];
  let last = 0;
  for (const m of s.matchAll(TOKEN)) {
    if (m.index > last) out.push({ t: s.slice(last, m.index) });
    const role = m[1] === '&';
    const id = Number(m[2]);
    const mine = role ? id === EVERYONE || !!me?.roles?.includes(id) : id === me?.id;
    out.push({ t: label(role, id), mention: { role, id, me: mine, color: role ? dir.roles[id]?.color || '' : '' } });
    last = m.index + m[0].length;
  }
  if (last < s.length) out.push({ t: s.slice(last) });
  return out;
}
