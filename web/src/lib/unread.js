// A text channel is unread when someone else posted after the newest message
// you've seen. The server sends both ids with the channel list.
export const isUnread = (ch) => ch.kind === 'text' && (ch.lastMessage ?? 0) > (ch.lastRead ?? 0);

// Whether to show the unread mark: not for muted channels or a muted server.
// (Mention counts still show.)
export const showsUnread = (ch, serverMuted) => isUnread(ch) && !ch.muted && !serverMuted;
