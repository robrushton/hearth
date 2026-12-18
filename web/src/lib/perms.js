// Permission bits; must match the Go constants in backend/auth.go.
export const P = {
  ADMIN: 1 << 0,
  MANAGE_ROLES: 1 << 1,
  MANAGE_CHANNELS: 1 << 2,
  MANAGE_MESSAGES: 1 << 3,
  PIN_MESSAGES: 1 << 4,
  SEND_MESSAGES: 1 << 5,
  UPLOAD_IMAGES: 1 << 6,
  ADD_REACTIONS: 1 << 7,
  CONNECT: 1 << 8,
  SPEAK: 1 << 9,
  STREAM: 1 << 10,
  CREATE_INVITES: 1 << 11,
  KICK_MEMBERS: 1 << 12,
  MOVE_MEMBERS: 1 << 13,
};

// Shown in the role editor, in this order.
export const PERM_INFO = [
  { group: 'General' },
  { bit: P.ADMIN, name: 'Administrator', desc: 'Every permission, sees every channel, and can manage administrator roles. Give carefully.' },
  { bit: P.MANAGE_ROLES, name: 'Manage roles', desc: "Create, edit, assign and delete roles, but only ones with permissions they have themselves." },
  { bit: P.MANAGE_CHANNELS, name: 'Manage channels', desc: 'Create channels and choose which roles can see them.' },
  { bit: P.CREATE_INVITES, name: 'Create invites', desc: 'Make and revoke the codes people need to sign up.' },
  { bit: P.KICK_MEMBERS, name: 'Kick members', desc: 'Remove someone from the server. Their messages stay; they need a new invite to come back.' },
  { group: 'Text' },
  { bit: P.SEND_MESSAGES, name: 'Send messages', desc: '' },
  { bit: P.UPLOAD_IMAGES, name: 'Post images and videos', desc: '' },
  { bit: P.ADD_REACTIONS, name: 'Add reactions', desc: '' },
  { bit: P.PIN_MESSAGES, name: 'Pin messages', desc: 'Pinned messages are kept past the retention window.' },
  { bit: P.MANAGE_MESSAGES, name: 'Manage messages', desc: "Delete anyone's messages, and pin or unpin." },
  { group: 'Voice' },
  { bit: P.CONNECT, name: 'Connect', desc: 'Join voice channels.' },
  { bit: P.SPEAK, name: 'Speak', desc: '' },
  { bit: P.STREAM, name: 'Video', desc: 'Share their screen and turn on their webcam.' },
  { bit: P.MOVE_MEMBERS, name: 'Mute & move members', desc: 'Server-mute people in voice, and drag them to another voice channel.' },
];
