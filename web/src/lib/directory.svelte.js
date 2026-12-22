// Who's who on this server, by account id (text, like "12"): filled from
// /api/users and /api/roles. People are ids everywhere in the app and only get
// a name when drawn, so a rename shows everywhere at once, and two people may
// have the same name.
export const dir = $state({ users: {}, roles: {}, named: {} });

// How many people go by each name, to tell namesakes apart.
function countNames() {
  const n = {};
  for (const u of Object.values(dir.users)) n[u.name.toLowerCase()] = (n[u.name.toLowerCase()] ?? 0) + 1;
  dir.named = n;
}

// users includes removed members (gone: true) whose messages are still here.
export function setDirectory(users, roles) {
  dir.users = Object.fromEntries(users.map((u) => [u.id, u]));
  dir.roles = Object.fromEntries(roles.map((r) => [r.id, r]));
  countNames();
}

export function setName(id, name) {
  if (!dir.users[id]) return;
  dir.users[id].name = name;
  countNames();
}

// "Ada", or "Ada#12" when somebody else is called that too.
const tagged = (id, name) => ((dir.named[name.toLowerCase()] ?? 0) > 1 ? `${name}#${id}` : name);

export const nameOf = (id) => {
  const name = dir.users[id]?.name;
  return name ? tagged(id, name) : '…';
};

// A message's author (or a reply preview's).
export const authorName = (m) => (dir.users[m?.authorId] ? nameOf(m.authorId) : (m?.author ?? ''));

export const byName = (ids) => [...ids].sort((a, b) => nameOf(a).localeCompare(nameOf(b)));
