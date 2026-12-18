// Who's who on this server, by permanent id: filled from /api/users and
// /api/roles. Names are looked up here when drawing authors and @mentions,
// so a rename shows everywhere at once.
export const dir = $state({ users: {}, roles: {} });

export function setDirectory(users, roles) {
  dir.users = Object.fromEntries(users.map((u) => [u.id, u]));
  dir.roles = Object.fromEntries(roles.map((r) => [r.id, r]));
}

// A message's author as they're called now (falls back to the stored name).
export const authorName = (m) => dir.users[m?.authorId]?.name ?? m?.author ?? '';
