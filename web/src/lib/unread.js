// A text channel is unread when someone else posted after the newest message
// you've seen. The server sends both ids with the channel list.
export const isUnread = (ch) => ch.kind === 'text' && (ch.lastMessage ?? 0) > (ch.lastRead ?? 0);
