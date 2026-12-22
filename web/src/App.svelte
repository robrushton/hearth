<script>
  import { isVideo } from './lib/embeds.js';
  import { previewText } from './lib/markdown.js';
  import { isUnread, showsUnread } from './lib/unread.js';
  import { mentionsMe, mentionables } from './lib/mentions.js';
  import { setDirectory, authorName } from './lib/directory.svelte.js';
  import { sounds } from './lib/sounds.js';
  import Avatar from './components/Avatar.svelte';
  import { avatars } from './lib/avatars.svelte.js';
  import { api, connectSocket } from './lib/api.js';
  import { Voice } from './lib/voice.svelte.js';
  import Login from './components/Login.svelte';
  import Sidebar from './components/Sidebar.svelte';
  import Chat from './components/Chat.svelte';
  import VoiceView from './components/VoiceView.svelte';
  import Icon from './components/Icon.svelte';
  import VolumeMenu from './components/VolumeMenu.svelte';
  import PinsMenu from './components/PinsMenu.svelte';
  import SearchBar from './components/SearchBar.svelte';
  import ServerSettings from './components/ServerSettings.svelte';
  import ChannelDialog from './components/ChannelDialog.svelte';
  import VoiceSettings from './components/VoiceSettings.svelte';
  import { installKeybinds } from './lib/keybinds.svelte.js';
  import DirectMessages from './components/DirectMessages.svelte';
  import AccountDialog from './components/AccountDialog.svelte';
  import RecoveryCode from './components/RecoveryCode.svelte';
  import Soundboard from './components/Soundboard.svelte';
  import ThreadsMenu from './components/ThreadsMenu.svelte';
  import { board, loadSounds, playLocal, soundById } from './lib/soundboard.svelte.js';
  import { setPersonalSounds } from './lib/sounds.js';
  import { P } from './lib/perms.js';
  import { tick, untrack } from 'svelte';

  let me = $state(null); // { name, perms, roles } once signed in
  let authChecked = $state(false);
  const username = $derived(me?.name ?? '');
  const signedIn = $derived(!!me);
  const can = (p) => !!me && (me.perms & p) === p;
  let roles = $state([]); // every role, highest first
  let users = $state([]); // every account with its role ids
  // People and roles for @mention suggestions (@everyone needs Manage messages).
  const mentionList = $derived(mentionables(can(P.MANAGE_MESSAGES)));
  let settingsOpen = $state(false);
  let accountOpen = $state(false);

  api.me().then((m) => (me = m)).catch(() => {}).finally(() => (authChecked = true));

  // A name's color is that of the highest role they hold that has one.
  const colorOf = $derived.by(() => {
    const byName = new Map(users.map((u) => [u.name, u.roles]));
    return (name) => {
      const held = byName.get(name);
      if (!held) return '';
      return roles.find((r) => r.color && held.includes(r.id))?.color ?? '';
    };
  });

  async function loadDirectory() {
    try {
      [roles, users] = await Promise.all([api.roles(), api.users()]);
      setDirectory(users, roles);
      for (const u of users) avatars[u.name] = u.avatar || '';
    } catch (e) {
      console.warn('could not load roles', e);
    }
  }

  // Keep voice in step with what our roles allow.
  $effect(() => {
    if (!me) return;
    // Nobody talks in the AFK channel (the server enforces it too).
    const speak = can(P.SPEAK) && !(afk.channelId && voice.channelId === afk.channelId);
    const stream = can(P.STREAM);
    untrack(() => voice.setPerms({ speak, stream }));
  });
  let channels = $state([]);
  let selectedId = $state(null);
  let messages = $state({}); // channelId -> Message[]
  let hasMore = $state({}); // channelId -> bool
  let pins = $state({}); // channelId -> pinned Message[], newest pin first
  let afk = $state({ channelId: 0, minutes: 10 }); // AFK voice channel; 0 = none
  let soundboardAt = $state(null); // the rect of the button that opened the soundboard

  // Entrance and exit sounds people picked replace the join / leave chime.
  setPersonalSounds((name, kind) => {
    if (voice.deafened) return true; // deafened: nothing at all
    const u = users.find((u) => u.name.toLowerCase() === name.toLowerCase());
    const s = soundById(kind === 'join' ? u?.joinSound : u?.leaveSound);
    if (!s) return false;
    playLocal(s, name === username ? 1 : voice.volumeOf(name).voice);
    return true;
  });
  function toggleSoundboard(rect) {
    soundboardAt = soundboardAt ? null : rect;
  }

  // AFK: after afk.minutes in voice without talking, move ourselves there.
  // Activity: talking, switching channel, muting or deafening, push to talk.
  let lastActive = Date.now();
  $effect(() => {
    voice.channelId;
    voice.muted;
    voice.deafened;
    voice.talking;
    lastActive = Date.now();
  });
  $effect(() => {
    if (voice.speaking.includes(username)) lastActive = Date.now();
  });
  $effect(() => {
    const t = setInterval(() => {
      if (voice.speaking.includes(username)) lastActive = Date.now(); // a long, unbroken talk
      const target = channels.find((c) => c.id === afk.channelId && c.kind === 'voice');
      if (!target || voice.status !== 'connected' || voice.channelId === target.id) return;
      if (Date.now() - lastActive < afk.minutes * 60_000) return;
      voice.join(target.id);
      showToast(`Moved you to ${target.name} after ${afk.minutes} minute${afk.minutes === 1 ? '' : 's'} without talking.`);
    }, 15_000);
    return () => clearInterval(t);
  });
  let categories = $state([]); // sidebar categories, in order
  let uploadLimits = $state({ image: 10, video: 100 }); // MB, from the server
  let retentionDays = $state(0); // server deletes unpinned messages older than this (0 = never)
  let serverName = $state('Hearth'); // set by an admin in Server settings
  let serverNameKnown = $state(false); // loaded from the server yet
  let chat = $state(); // Chat component, for jumping to a pinned message
  let voiceMembers = $state({}); // channelId -> names (from server)
  let voiceSharing = $state({}); // channelId -> names screen sharing (from server)
  let online = $state([]);
  let typing = $state([]); // [{ channelId, user, until }]
  let now = $state(Date.now());
  let connected = $state(false);
  let volumeMenu = $state(null); // { name, x, y } while the volume popover is open
  let toast = $state('');
  let toastTimer;

  function showToast(msg) {
    toast = msg;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (toast = ''), 4000);
  }
  let socket = null;

  const voice = new Voice({
    onJoin: (channelId) => socket?.send({ type: 'voice_join', channelId }),
    onLeave: () => socket?.send({ type: 'voice_leave' }),
    onShare: (sharing) => socket?.send({ type: 'voice_share', sharing }),
  });

  const selected = $derived(channels.find((c) => c.id === selectedId));
  const serverChannels = $derived(channels.filter((c) => !c.dm));
  const firstText = () => serverChannels.find((c) => c.kind === 'text' && !c.parentId);
  // A direct message goes by the other person's current name.
  $effect(() => {
    const byId = new Map(users.map((u) => [u.id, u.name]));
    for (const c of channels) {
      if (!c.dm) continue;
      const them = c.dm.find((p) => p.id !== me?.id);
      const name = byId.get(them?.id) ?? them?.name ?? 'Someone';
      if (c.name !== name) c.name = name;
    }
  });
  async function openDM(name) {
    try {
      const ch = await api.openDM(name);
      if (!channels.some((c) => c.id === ch.id)) channels.push(ch);
      select(channels.find((c) => c.id === ch.id));
    } catch (e) {
      showToast(e.message);
    }
  }
  // The call view shows voice problems itself; elsewhere they'd go unseen.
  $effect(() => {
    if (voice.error && untrack(() => selected?.kind) !== 'voice') {
      showToast(voice.error);
      voice.error = '';
    }
  });
  const typingIn = (id) => typing.filter((t) => t.channelId === id && t.until > now).map((t) => t.user);

  // The thread open beside the selected channel.
  let threadId = $state(null);
  let navOpen = $state(false); // phones: the channel list slides over the chat
  let threadChat = $state();
  let renamingThread = $state(false);
  let threadName = $state('');
  const thread = $derived(channels.find((c) => c.id === threadId && c.parentId === selectedId) ?? null);

  // Everything a <Chat> needs to show and post in one channel (or thread).
  function chatProps(ch) {
    return {
      retentionDays, uploadLimits, channel: ch, username, colorOf, me, mentionList: ch.dm ? [] : mentionList,
      perms: {
        send: can(P.SEND_MESSAGES) && !ch.dm?.some((p) => p.gone),
        upload: can(P.UPLOAD_IMAGES),
        react: can(P.ADD_REACTIONS),
        pin: !!ch.dm || can(P.PIN_MESSAGES) || can(P.MANAGE_MESSAGES),
        manage: !ch.dm && can(P.MANAGE_MESSAGES),
      },
      messages: messages[ch.id],
      hasMore: hasMore[ch.id],
      typingUsers: typingIn(ch.id),
      onSend: (content, imageUrl, replyTo) => socket?.send({ type: 'send', channelId: ch.id, content, imageUrl, replyTo }) ?? false,
      onReact: (messageId, emoji, on) => socket?.send({ type: 'react', messageId, emoji, on }) ?? false,
      onEdit: (messageId, content) => socket?.send({ type: 'edit', messageId, content }) ?? false,
      onPin: (messageId, on) => socket?.send({ type: 'pin', messageId, on }) ?? false,
      onDelete: (messageId) => socket?.send({ type: 'delete', messageId }) ?? false,
      onLoadOlder: () => loadOlder(ch.id),
      onTyping: () => socket?.send({ type: 'typing', channelId: ch.id }),
    };
  }

  // The message a thread started from, if it's loaded (null when it's gone).
  let fetchedRoots = $state({});
  function threadRootOf(t) {
    const m = messages[t.parentId]?.find((x) => x.id === t.rootMessage);
    if (m) return m;
    if (!(t.rootMessage in fetchedRoots)) {
      fetchedRoots[t.rootMessage] = undefined;
      api.message(t.rootMessage).then((m) => (fetchedRoots[t.rootMessage] = m)).catch(() => (fetchedRoots[t.rootMessage] = null));
    }
    return fetchedRoots[t.rootMessage];
  }
  function openThreadChannel(t) {
    threadId = t.id;
    renamingThread = false;
    if (!messages[t.id]) loadMessages(t.id);
  }
  // A message's thread button: open its thread, or start one.
  async function onThread(m) {
    const have = m.thread && channels.find((c) => c.id === m.thread.id);
    if (have) return openThreadChannel(have);
    try {
      const t = await api.startThread(m.id, '');
      if (!channels.some((c) => c.id === t.id)) channels.push(t);
      openThreadChannel(channels.find((c) => c.id === t.id));
    } catch (e) {
      showToast(e.message);
    }
  }
  async function saveThreadName(e) {
    e.preventDefault();
    if (!renamingThread) return;
    renamingThread = false;
    const name = threadName.trim();
    if (!name || name === thread.name) return;
    try {
      const t = await api.renameThread(thread.id, name);
      thread.name = t.name;
    } catch (err) {
      showToast(err.message);
    }
  }

  $effect(() => {
    const id = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(id);
  });

  // Connect the WebSocket whenever we have a username.
  // Desktop app: tell the server rail this server's name and whether we're in
  // voice; leave voice when it's joined on another server.
  const desktop = window.hearthDesktop;
  $effect(() => {
    desktop?.setInfo?.({
      name: serverNameKnown ? serverName : '',
      inVoice: voice.channelId !== null,
      unread: channels.some((c) => showsUnread(c, me?.notify?.muted)),
      mentions: channels.reduce((n, c) => n + (isUnread(c) ? (c.mentions ?? 0) : 0), 0),
    });
  });

  // Unread channels: the open channel counts as read while this window has
  // focus (in the desktop app, while this server is the one on screen).
  let focused = $state(document.hasFocus());
  $effect(() => {
    const on = () => (focused = document.hasFocus());
    window.addEventListener('focus', on);
    window.addEventListener('blur', on);
    return () => {
      window.removeEventListener('focus', on);
      window.removeEventListener('blur', on);
    };
  });
  // Where the "New" divider goes: what was last read when you opened the
  // channel (or came back to the window), before it's marked read.
  let unreadFrom = $state(null); // { id: channel id, after: message id }
  $effect(() => {
    const id = selected?.id;
    if (!focused || !id) return;
    untrack(() => {
      const ch = selected;
      if (isUnread(ch)) {
        if (unreadFrom?.id !== id) unreadFrom = { id, after: ch.lastRead };
      } else if (unreadFrom?.id !== id) unreadFrom = null;
    });
  });
  $effect(() => {
    const ch = selected;
    if (!focused || !ch || !isUnread(ch) || !messages[ch.id]) return;
    ch.lastRead = ch.lastMessage;
    ch.mentions = 0;
    api.markRead(ch.id, ch.lastMessage).catch(() => {});
  });
  // An open thread counts as read the same way.
  $effect(() => {
    const ch = thread;
    if (!focused || !ch || !isUnread(ch) || !messages[ch.id]) return;
    ch.lastRead = ch.lastMessage;
    ch.mentions = 0;
    api.markRead(ch.id, ch.lastMessage).catch(() => {});
  });
  $effect(() => desktop?.onLeaveVoice?.(() => voice.leave()));
  // Clicking a mention notification opens that channel.
  $effect(() => desktop?.onOpenChannel?.((id) => {
    const ch = channels.find((c) => c.id === id);
    if (ch) select(ch);
  }));

  // Keybinds (mute, deafen, push to talk) while signed in.
  $effect(() => {
    if (!signedIn) return;
    return untrack(() => installKeybinds(voice));
  });

  $effect(() => {
    if (!signedIn) return;
    untrack(() => voice.loadVolumes());
    const s = connectSocket({
      onEvent: handleEvent,
      onOpen: () => {
        connected = true;
        if (voice.channelId !== null && voice.status === 'connected') {
          s.send({ type: 'voice_join', channelId: voice.channelId, sharing: voice.sharing });
        }
        loadChannels();
        loadDirectory();
        loadSounds();
        api.config().then((c) => {
          retentionDays = c.retentionDays;
          if (c.maxUploadMB) uploadLimits = { image: c.maxUploadMB, video: c.maxVideoMB };
          afk = { channelId: c.afkChannelId ?? 0, minutes: c.afkMinutes ?? 10 };
          if (c.serverName) {
            serverName = c.serverName;
            serverNameKnown = true;
          }
        }).catch(() => {});
        // refetch open channels so nothing sent while offline is missed
        for (const id of Object.keys(messages)) loadMessages(Number(id));
      },
      onClose: () => {
        connected = false;
        // signed out elsewhere (or the session expired)?
        api.me().catch((e) => e.status === 401 && signedOut());
      },
    });
    socket = s;
    return () => {
      s.close();
      socket = null;
    };
  });

  async function loadChannels() {
    [channels, categories] = await Promise.all([api.channels(), api.categories()]);
    if (!selected) selectedId = firstText()?.id ?? null;
    if (selected?.kind === 'text' && !messages[selectedId]) loadMessages(selectedId);
  }

  async function loadMessages(id) {
    const list = await api.messages(id);
    messages[id] = list;
    hasMore[id] = list.length === 50;
    pins[id] = await api.pins(id);
  }

  function updatePins(m) {
    const rest = (pins[m.channelId] ?? []).filter((x) => x.id !== m.id);
    pins[m.channelId] = m.pinnedAt ? [m, ...rest].sort((a, b) => b.pinnedAt - a.pinnedAt) : rest;
  }

  async function loadOlder(id = selectedId) {
    const list = messages[id];
    if (!list?.length) return;
    const older = await api.messages(id, list[0].id);
    messages[id] = [...older, ...messages[id]];
    hasMore[id] = older.length === 50;
  }

  function handleEvent(e) {
    switch (e.type) {
      case 'state':
        voiceMembers = e.voice ?? {};
        voiceSharing = e.sharing ?? {};
        online = e.online ?? [];
        break;
      case 'message': {
        const m = e.message;
        const list = messages[m.channelId];
        if (list && !list.some((x) => x.id === m.id)) list.push(m);
        const ch = channels.find((c) => c.id === m.channelId);
        if (ch?.dm) ch.lastAt = m.createdAt; // moves it to the top
        if (m.author !== username) {
          if (ch && m.id > (ch.lastMessage ?? 0)) {
            ch.lastMessage = m.id;
            const repliedToMe = m.replyTo && (m.replyTo.authorId ? m.replyTo.authorId === me?.id : m.replyTo.author === username);
            alertFor(ch, m, !!ch.dm || mentionsMe(m.content, me) || repliedToMe);
          }
        }
        typing = typing.filter((t) => !(t.channelId === m.channelId && t.user === m.author));
        break;
      }
      case 'message_updated': {
        const m = e.message;
        const list = messages[m.channelId];
        const i = list?.findIndex((x) => x.id === m.id) ?? -1;
        if (i >= 0) list[i] = m;
        if (pins[m.channelId]) updatePins(m);
        // keep reply previews of this message in step with an edit
        for (const x of list ?? []) {
          if (x.replyTo?.id === m.id && !x.replyTo.deleted) {
            x.replyTo = { ...x.replyTo, content: m.content.split(/\s+/).join(' ').slice(0, 140) };
          }
        }
        break;
      }
      case 'message_deleted': {
        if (pins[e.channelId]) pins[e.channelId] = pins[e.channelId].filter((x) => x.id !== e.messageId);
        const list = messages[e.channelId];
        if (!list) break;
        messages[e.channelId] = list
          .filter((x) => x.id !== e.messageId)
          .map((x) => (x.replyTo?.id === e.messageId ? { ...x, replyTo: { id: e.messageId, deleted: true } } : x));
        break;
      }
      case 'avatar_changed':
        avatars[e.user] = e.avatar ?? '';
        if (me && e.user === me.name) me = { ...me, avatar: e.avatar ?? '' };
        break;
      case 'channel_deleted':
        channelGone(e.channelId);
        break;
      case 'channel_read': {
        // Read on another of your devices.
        const ch = channels.find((c) => c.id === e.channelId);
        if (!ch || e.messageId <= (ch.lastRead ?? 0)) break;
        ch.lastRead = e.messageId;
        if (!isUnread(ch)) ch.mentions = 0;
        break;
      }
      case 'layout_changed':
        loadChannels();
        break;
      case 'channel_created':
        if (!channels.some((c) => c.id === e.channel.id)) channels.push(e.channel);
        break;
      case 'channel_updated': {
        const ch = channels.find((c) => c.id === e.channel.id);
        if (ch) ch.name = e.channel.name;
        break;
      }
      case 'typing':
        if (e.user === username) break;
        typing = [
          ...typing.filter((t) => !(t.channelId === e.channelId && t.user === e.user) && t.until > Date.now()),
          { channelId: e.channelId, user: e.user, until: Date.now() + 4000 },
        ];
        break;
      case 'perms_changed':
        refreshAccess();
        break;
      case 'sounds_changed':
        loadSounds();
        loadDirectory();
        break;
      case 'sound_play': {
        const s = soundById(e.soundId);
        if (!s || voice.channelId !== e.channelId || voice.deafened) break;
        const gain = e.user === username ? 1 : voice.volumeOf(e.user).voice; // muting someone mutes their sounds too
        if (gain > 0) playLocal(s, gain);
        board.recent = { user: e.user, sound: s, at: Date.now() };
        break;
      }
      case 'member_removed':
        loadChannels(); // a direct message with them can't be written in any more
        loadDirectory();
        break;
      case 'server_mute':
        loadDirectory();
        break;
      case 'kicked':
        signedOut().then(() => showToast('You were removed from this server. You need a new invite to come back.'));
        break;
      case 'voice_elsewhere':
        voice.leftElsewhere(e.channelId);
        break;
      case 'voice_move': {
        const ch = channels.find((c) => c.id === e.channelId);
        if (ch && voice.channelId !== null && voice.channelId !== ch.id) {
          voice.join(ch.id);
          showToast(`${e.user} moved you to ${ch.name}.`);
        }
        break;
      }
      case 'server_updated':
        if (e.serverName) {
          serverName = e.serverName;
          serverNameKnown = true;
        } else {
          api.config().then((c) => (afk = { channelId: c.afkChannelId ?? 0, minutes: c.afkMinutes ?? 10 })).catch(() => {});
        }
        break;
      case 'user_renamed':
        applyRename(e.user, e.to);
        break;
      case 'error':
        console.warn('server error:', e.error);
        showToast(e.error);
        break;
    }
  }

  // Roles or channel access changed: refetch what we may see and do.
  async function refreshAccess() {
    try {
      me = await api.me();
    } catch {
      return;
    }
    await loadChannels();
    loadDirectory();
    const visible = new Set(channels.map((c) => c.id));
    for (const id of Object.keys(messages)) {
      if (!visible.has(Number(id))) {
        delete messages[id];
        delete pins[id];
      }
    }
    if (voice.channelId !== null && !visible.has(voice.channelId)) {
      voice.leave();
      showToast('You no longer have access to that voice channel.');
    } else if (voice.channelId !== null && !can(P.CONNECT)) {
      voice.leave();
    }
    if (!selected) selectedId = firstText()?.id ?? null;
    if (selected?.kind === 'text' && !messages[selectedId]) loadMessages(selectedId);
  }

  // Someone renamed themselves: their messages, reactions and pins follow.
  // Someone @mentioned you (or replied to you). Counted until you read the
  // channel; a ping, and in the desktop app a notification, unless you're
  // looking at that channel right now.
  // A new message from someone else. Mentions (of you or your roles, or a
  // reply to you) are counted until you read the channel. Then, unless you're
  // looking at that channel: a sound and a notification, per your settings
  // (bell in the sidebar header): All messages / Only @mentions / Nothing.
  // A muted server stays silent; a muted channel only speaks up for mentions.
  // Direct messages count as mentions, and stay silent when muted.
  function alertFor(ch, m, isMention) {
    if (isMention) ch.mentions = (ch.mentions ?? 0) + 1;
    const n = me?.notify ?? { muted: false, level: 'mentions' };
    if (n.muted || n.level === 'none' || (ch.dm && ch.muted)) return;
    if (!isMention && (n.level !== 'all' || ch.muted)) return;
    if (focused && selectedId === ch.id) return;
    if (isMention) sounds.mention();
    else sounds.message();
    const note = {
      title: ch.dm ? `${authorName(m)} (direct message)` : `${authorName(m)} in #${ch.name}`,
      body: previewText(m.content).slice(0, 200) || (m.imageUrl ? (isVideo(m.imageUrl) ? 'Sent a video' : 'Sent an image') : ''),
      channelId: ch.id,
    };
    if (desktop?.notify) desktop.notify(note);
    else if (typeof Notification !== 'undefined' && Notification.permission === 'granted' && !(focused && !document.hidden)) {
      // In a browser: a system notification while this tab isn't in front.
      const pop = new Notification(note.title, { body: note.body, icon: '/favicon.svg', tag: `hearth-${ch.id}` });
      pop.onclick = () => {
        window.focus();
        select(ch);
        pop.close();
      };
    }
  }

  // Notification settings: the whole server (channelId 0) or one channel.
  async function setNotify(channelId, patch) {
    try {
      const saved = await api.setNotify({ channelId, ...patch });
      if (channelId === 0) me = { ...me, notify: saved };
      else {
        const ch = channels.find((c) => c.id === channelId);
        if (ch) ch.muted = saved.muted;
      }
    } catch (e) {
      showToast(e.message);
    }
  }

  function applyRename(from, to) {
    if (from in avatars) {
      avatars[to] = avatars[from];
      delete avatars[from];
    }
    const fix = (n) => (n === from ? to : n);
    const fixMsg = (m) => {
      m.author = fix(m.author);
      if (m.pinnedBy) m.pinnedBy = fix(m.pinnedBy);
      if (m.replyTo?.author) m.replyTo.author = fix(m.replyTo.author);
      for (const r of m.reactions ?? []) r.users = r.users.map(fix);
    };
    for (const list of Object.values(messages)) list.forEach(fixMsg);
    for (const list of Object.values(pins)) list.forEach(fixMsg);
    typing = typing.map((t) => ({ ...t, user: fix(t.user) }));
    if (voice.volumes[from]) {
      voice.volumes[to] = voice.volumes[from];
      delete voice.volumes[from];
    }
    loadDirectory();
    if (me?.name === from) {
      me = { ...me, name: to };
      voice.rejoin(); // the call identity is the name
    }
  }

  function select(ch) {
    navOpen = false;
    if (ch.parentId) {
      // A thread: its channel, with the thread open beside it.
      const parent = channels.find((c) => c.id === ch.parentId);
      if (parent) select(parent);
      openThreadChannel(ch);
      return;
    }
    if (selectedId !== ch.id) threadId = null;
    selectedId = ch.id;
    if (ch.kind === 'text') {
      if (!messages[ch.id]) loadMessages(ch.id);
    } else if (voice.channelId !== ch.id) {
      voice.join(ch.id);
    }
  }

  // Search result: open its channel (loading it first) and scroll to it.
  async function jumpToMessage(m) {
    const ch = channels.find((c) => c.id === m.channelId);
    if (!ch) return;
    if (!messages[ch.id]) await loadMessages(ch.id);
    select(ch);
    await tick();
    (ch.parentId ? threadChat : chat)?.jumpTo(m.id);
  }

  // LIVE button: open the voice channel (joining if needed) with their stream large.
  function watch(ch, name) {
    selectedId = ch.id;
    voice.join(ch.id, { watch: name });
  }

  // Create / delete channel dialog: { mode: 'create', kind } or { mode: 'delete', channel }
  let channelDialog = $state(null);
  let voiceSettingsOpen = $state(false);

  function create(kind, categoryId = 0) {
    channelDialog = { mode: 'create', kind, categoryId };
  }

  // Sidebar drag: show the new order at once, then save it (everyone gets
  // layout_changed and reloads; on failure we reload to undo).
  function saveLayout(layout) {
    categories = layout.categories.map((id, i) => ({ ...categories.find((c) => c.id === id), position: i }));
    const pos = new Map(layout.channels.map((c, i) => [c.id, { ...c, i }]));
    channels = channels
      .map((ch) => (pos.has(ch.id) ? { ...ch, categoryId: pos.get(ch.id).categoryId, position: pos.get(ch.id).i } : ch))
      .sort((a, b) => a.position - b.position || a.id - b.id);
    api.setLayout(layout).catch((err) => {
      showToast(err.message);
      loadChannels();
    });
  }

  function categoryAction(action, id, name) {
    const run = (p) => p.catch((err) => showToast(err.message));
    if (action === 'create') run(api.createCategory(name));
    else if (action === 'rename') run(api.renameCategory(id, name));
    else if (action === 'delete' && confirm(`Delete the category "${name}"? Its channels stay, without a category.`)) run(api.deleteCategory(id));
  }

  function channelDone(ch) {
    channelDialog = null;
    if (!ch) return; // deleted: the channel_deleted event updates everyone
    if (!channels.some((c) => c.id === ch.id)) channels.push(ch);
    select(ch);
  }

  function channelGone(id) {
    if (threadId === id) threadId = null;
    channels = channels.filter((c) => c.id !== id);
    delete messages[id];
    delete pins[id];
    if (voice.channelId === id) voice.leave();
    if (selectedId === id) {
      const next = firstText();
      if (next) select(next);
      else selectedId = null;
    }
  }

  let recoveryCode = $state(''); // just made: shown once
  function login({ recoveryCode: code = '', ...m }) {
    me = m;
    recoveryCode = code;
  }

  async function logout() {
    await api.logout().catch(() => {});
    await signedOut();
  }

  // Moderator actions on someone (right-click menu, dragging in the sidebar).
  const modRun = (fn) => fn().catch((err) => showToast(err.message));
  const memberVoiceChannel = (name) => Number(Object.keys(voiceMembers).find((id) => voiceMembers[id].includes(name)) ?? 0);
  function modFor(name) {
    if (name === username) return null;
    const canMove = can(P.MOVE_MEMBERS);
    const canKick = can(P.KICK_MEMBERS);
    if (!canMove && !canKick) return null;
    const inCh = memberVoiceChannel(name);
    return {
      canMove,
      canKick,
      serverMuted: !!users.find((u) => u.name === name)?.serverMuted,
      inVoice: inCh !== 0,
      channels: channels.filter((c) => c.kind === 'voice' && c.id !== inCh),
      onMute: (muted) => modRun(() => api.serverMute(name, muted)),
      onMove: (id) => modRun(() => api.moveMember(name, id)),
      onKick: () => modRun(() => api.kick(name)),
    };
  }

  async function signedOut() {
    await voice.leave();
    me = null;
    accountOpen = settingsOpen = false;
    recoveryCode = '';
    channels = [];
    messages = {};
    pins = {};
    roles = [];
    users = [];
    selectedId = null;
  }
</script>

{#if !authChecked}
  <div class="loading"></div>
{:else if !me}
  <Login onLogin={login} />
{:else}
  <div class="app" class:nav-open={navOpen}>
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div class="scrim" onclick={() => (navOpen = false)}></div>
    {#snippet dmList()}
      <DirectMessages dms={channels.filter((c) => c.dm)} {users} {me} {online} {selectedId} serverMuted={me.notify?.muted} onSelect={select} onOpen={openDM} />
    {/snippet}
    <Sidebar dms={dmList} {serverName} channels={serverChannels} {selectedId} {voiceMembers} {voiceSharing} {voice} {username} {connected} {colorOf}
      notify={me?.notify ?? { muted: false, level: 'mentions' }} desktopApp={!!desktop?.notify} onNotify={(p) => setNotify(0, p)}
      canCreate={can(P.MANAGE_CHANNELS)} canSettings={can(P.ADMIN) || can(P.MANAGE_ROLES) || can(P.MANAGE_CHANNELS) || can(P.CREATE_INVITES)}
      onSelect={select} onWatch={watch} onVolumeMenu={(m) => (volumeMenu = m)}
      {categories} onLayout={saveLayout} onCategory={categoryAction}
      canMove={can(P.MOVE_MEMBERS)} serverMutedNames={users.filter((u) => u.serverMuted).map((u) => u.name)}
      onMove={(name, id) => modRun(() => api.moveMember(name, id))} onSoundboard={toggleSoundboard} openThreadId={thread?.id ?? null}
      onCreate={create} onVoiceSettings={() => (voiceSettingsOpen = true)} onDelete={(ch) => (channelDialog = { mode: 'delete', channel: ch })} onSettings={() => (settingsOpen = true)} onAccount={() => (accountOpen = true)} />

    <main>
      {#if selected}
        <header>
          <button class="icon menu" title="Channels" aria-label="Show channels" onclick={() => (navOpen = true)}><Icon name="menu" size={20} /></button>
          {#if selected.dm}<Avatar name={selected.name} />{:else}<Icon name={selected.kind === 'text' ? 'hash' : 'speaker'} size={20} />{/if}
          <h1>{selected.name}</h1>
          {#if selected.private}<span class="lock" title="Private channel"><Icon name="lock" size={14} /></span>{/if}
          <SearchBar channel={selected} {channels} {colorOf} onJump={jumpToMessage} />
          {#if selected.kind === 'text'}
            <button class="icon mute" class:on={selected.muted} title={selected.dm ? (selected.muted ? 'Unmute' : 'Mute: no sounds or notifications') : selected.muted ? 'Unmute channel' : 'Mute channel: no unread mark or sounds (mentions still count)'}
              aria-pressed={!!selected.muted} onclick={() => setNotify(selected.id, { muted: !selected.muted })}>
              <Icon name={selected.muted ? 'bell-off' : 'bell'} size={18} /></button>
            {#if !selected.dm}<ThreadsMenu threads={channels.filter((c) => c.parentId === selected.id)} onOpen={openThreadChannel} />{/if}
            <PinsMenu pins={pins[selected.id] ?? []} {retentionDays} canPin={!!selected.dm || can(P.PIN_MESSAGES) || can(P.MANAGE_MESSAGES)}
              onJump={(id) => chat?.jumpTo(id)}
              onUnpin={(m) => socket?.send({ type: 'pin', messageId: m.id, on: false }) ?? false} />
          {/if}
        </header>
        <div class="body">
          {#if selected.kind === 'text'}
            <Chat bind:this={chat} {...chatProps(selected)} onThread={selected.dm ? undefined : onThread}
              unreadAfter={unreadFrom?.id === selected.id ? unreadFrom.after : null}
              onClearUnread={() => (unreadFrom = null)} />
            {#if thread}
              <aside class="thread-panel" aria-label="Thread">
                <div class="thread-head">
                  <Icon name="thread" size={18} />
                  {#if renamingThread}
                    <form class="thread-rename" onsubmit={saveThreadName}>
                      <!-- svelte-ignore a11y_autofocus -->
                      <input bind:value={threadName} maxlength="60" autofocus onblur={saveThreadName}
                        onkeydown={(e) => e.key === 'Escape' && (renamingThread = false)} aria-label="Thread name" />
                    </form>
                  {:else}
                    <h2 title={thread.name}>{thread.name}</h2>
                    <button class="icon" title="Rename thread" onclick={() => { threadName = thread.name; renamingThread = true; }}>
                      <Icon name="pencil" size={15} /></button>
                  {/if}
                  <button class="icon" title="Close thread" onclick={() => (threadId = null)}><Icon name="x" size={18} /></button>
                </div>
                {#key thread.id}
                  <Chat bind:this={threadChat} {...chatProps(thread)} threadRoot={threadRootOf(thread)} />
                {/key}
              </aside>
            {:else if !selected.dm}
            <aside class="members">
              <h3>Online — {online.length}</h3>
              {#each online as name (name)}
                <button class="member" style:color={colorOf(name) || null} disabled={name === username}
                  title={name === username ? undefined : `Message ${name}`} onclick={() => openDM(name)}><Avatar name={name} />{name}</button>
              {/each}
            </aside>
            {/if}
          {:else}
            <VoiceView channel={selected} {voice} members={voiceMembers[selected.id] ?? []}
              sharers={voiceSharing[selected.id] ?? []}
              onJoin={(watchName) => voice.join(selected.id, { watch: watchName ?? null })}
              onVolumeMenu={(m) => (volumeMenu = m)} onSoundboard={toggleSoundboard} />
          {/if}
        </div>
      {:else}
        <p class="empty">No channels yet.</p>
      {/if}
    </main>
  </div>
  {#if settingsOpen}
    <ServerSettings {me} {roles} {users} channels={serverChannels} {serverName} {afk} onClose={() => (settingsOpen = false)} />
  {/if}
  {#if voiceSettingsOpen}
    <VoiceSettings onClose={() => (voiceSettingsOpen = false)} onAudioChange={() => voice.applyAudioSettings()} />
  {/if}
  {#if channelDialog}
    <ChannelDialog {...channelDialog} onDone={channelDone} onClose={() => (channelDialog = null)} />
  {/if}
  {#if accountOpen}
    <AccountDialog {me} {roles} mine={users.find((u) => u.name === me.name)} sounds={board.sounds} onRenamed={(m) => {
      const was = me.name;
      me = { ...me, ...m };
      if (was !== m.name) voice.rejoin(); // whichever of this and the user_renamed event comes first
    }} onLogout={logout} onRecoveryCode={(code) => { me = { ...me, recovery: true }; recoveryCode = code; }}
      onClose={() => (accountOpen = false)} />
  {/if}
  {#if recoveryCode}
    <RecoveryCode code={recoveryCode} username={me.username} {serverName} onClose={() => (recoveryCode = '')} />
  {/if}
  {#if soundboardAt && me}
    <Soundboard {me} {voice} anchor={soundboardAt} onClose={() => (soundboardAt = null)} />
  {/if}
  {#if volumeMenu}
    {#key volumeMenu}
      <VolumeMenu menu={volumeMenu} {voice} mod={modFor(volumeMenu.name)} onClose={() => (volumeMenu = null)} />
    {/key}
  {/if}
{/if}
{#if toast}<div class="toast" role="status">{toast}</div>{/if}

<style>
  .loading { height: 100vh; background: var(--bg-0); }
  .lock { color: var(--text-3); display: flex; }
  .app {
    display: grid;
    grid-template-columns: 260px minmax(0, 1fr);
    height: 100vh;
  }
  main { display: flex; flex-direction: column; min-width: 0; min-height: 0; background: var(--bg-2); }
  header .mute { color: var(--text-2); }
  header .mute.on { color: var(--warn); }
  header {
    height: 48px;
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 16px;
    border-bottom: 1px solid var(--border);
    color: var(--text-2);
  }
  h1 { font-size: 16px; margin: 0; color: var(--text-0); }
  .body { flex: 1; display: flex; min-height: 0; }
  .thread-panel {
    width: min(440px, 45%);
    flex: none;
    display: flex;
    flex-direction: column;
    min-height: 0;
    border-left: 1px solid var(--border);
    background: var(--bg-1);
  }
  .thread-panel :global(.chat) { min-width: 0; }
  .thread-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    color: var(--text-2);
  }
  .thread-head h2 { flex: 1; margin: 0; font-size: 15px; color: var(--text-0); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .thread-rename { flex: 1; }
  .thread-rename input { width: 100%; }
  .members {
    width: 220px;
    flex: none;
    background: var(--bg-1);
    padding: 16px 8px;
    overflow-y: auto;
  }
  .members h3 {
    font-size: 12px;
    text-transform: uppercase;
    color: var(--text-2);
    margin: 0 8px 8px;
  }
  .member { display: flex; align-items: center; gap: 10px; padding: 4px 8px; color: var(--text-1); width: 100%; background: none; text-align: left; border-radius: 4px; }
  .member:disabled { opacity: 1; cursor: default; }
  .member:hover:not(:disabled) { background: var(--bg-3); }
  .empty { margin: auto; color: var(--text-2); }
  .toast {
    position: fixed;
    bottom: 24px;
    left: 50%;
    transform: translateX(-50%);
    z-index: 30;
    background: #4a1d22;
    color: #ffd7da;
    padding: 10px 16px;
    border-radius: 8px;
    box-shadow: 0 6px 20px rgb(0 0 0 / 0.4);
  }
  .menu, .scrim { display: none; }
  @media (max-width: 900px) {
    .members { display: none; }
  }
  /* Phones: one column; the channel list is a drawer. */
  @media (max-width: 700px) {
    .app { grid-template-columns: minmax(0, 1fr); height: 100dvh; }
    .app > :global(.sidebar) {
      position: fixed;
      inset: 0 auto 0 0;
      width: min(300px, 85vw);
      z-index: 25;
      transform: translateX(-100%);
      transition: transform 0.2s ease;
      box-shadow: 4px 0 24px rgb(0 0 0 / 0.5);
    }
    .app.nav-open > :global(.sidebar) { transform: none; }
    .app.nav-open .scrim { display: block; position: fixed; inset: 0; z-index: 24; background: rgb(0 0 0 / 0.5); }
    .menu { display: flex; margin-left: -8px; }
    header { padding: 0 10px; gap: 6px; }
    h1 { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
    header :global(.search .box) { width: 34px; padding: 0 9px; }
    header :global(.search .box.focus) { position: absolute; right: 0; width: min(300px, 70vw); z-index: 2; }
    header :global(.search .panel) { position: fixed; left: 8px; right: 8px; top: 56px; width: auto; }
    header :global(.panel) { max-width: calc(100vw - 16px); }
    .body { position: relative; }
    .thread-panel { position: absolute; inset: 0; width: auto; z-index: 5; border-left: none; }
  }
</style>
