<script>
  import { isVideo } from '../lib/embeds.js';
  import Avatar from './Avatar.svelte';
  import Embed from './Embed.svelte';
  import { embedsFor } from '../lib/embeds.js';
  import { tick, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import EmojiPicker from './EmojiPicker.svelte';
  import { requestId } from '../lib/draft.svelte.js';
  import { api } from '../lib/api.js';
  import { encode, plain, mentionsMe, splitMentions } from '../lib/mentions.js';
  import { parseMarkdown, previewText } from '../lib/markdown.js';
  import { authorName, nameOf } from '../lib/directory.svelte.js';

  let {
    draft, channel, myId, messages, hasMore, typingUsers, retentionDays, perms, colorOf, me = null, mentionList = [],
    onSend, onEdit, onDelete, onReact, onPin, onLoadOlder, onTyping,
    unreadAfter = null, onClearUnread = () => {}, uploadLimits = { image: 10, video: 100 },
    onThread = null, // (message) => open or start its thread; null inside a thread
    threadRoot = undefined, // in a thread: the message it started from (null once deleted)
  } = $props();

  function ago(ms) {
    const s = (Date.now() - ms) / 1000;
    if (s < 60) return 'just now';
    if (s < 3600) return `${Math.floor(s / 60)}m ago`;
    if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
    return `${Math.floor(s / 86400)}d ago`;
  }

  let editingId = $state(null);
  let editText = $state('');
  let confirmDelete = $state(null); // message awaiting delete confirmation
  let picker = $state(null); // { messageId, x, y } while the emoji picker is open
  let flashId = $state(null); // message briefly highlighted after jumping to it
  let tappedId = $state(null); // touch screens: the message whose actions are showing
  let composer = $state();

  function startReply(m) {
    if (draft.busy) return;
    draft.replyingTo = m;
    cancelEdit();
    tick().then(() => composer?.focus());
  }

  function openPicker(e, m) {
    const r = e.currentTarget.getBoundingClientRect();
    picker = { messageId: m.id, x: r.right, y: r.bottom + 4 };
  }

  // Toggle my reaction: on if I haven't used this emoji on the message yet.
  function toggleReaction(m, emoji) {
    const mine = m.reactions?.find((r) => r.emoji === emoji)?.users.includes(myId);
    if (!onReact(m.id, emoji, !mine)) draft.error = 'Not connected; reaction not sent.';
  }

  function reactionTitle(r) {
    const who = r.users.map(nameOf);
    const names = who.length > 3 ? `${who.slice(0, 3).join(', ')} and ${who.length - 3} more` : who.join(', ');
    return `${names} reacted with ${r.emoji}`;
  }

  // Pin or unpin. Unpinning a message past the retention window means the
  // server will delete it within the hour, so say so first.
  function togglePin(m) {
    if (m.pinnedAt && expiresSoon(m) &&
      !confirm(`This message is older than ${retentionDays} days, so it will be deleted for good soon after you unpin it. Unpin anyway?`)) return;
    if (!onPin(m.id, !m.pinnedAt)) draft.error = 'Not connected; pin not changed.';
  }

  // Scroll to a message (a reply's original, or a pin), loading older pages if needed.
  export async function jumpTo(id, block = 'center') {
    stick = false; // don't let new pages or a channel switch pull us back to the bottom
    for (let i = 0; i < 40; i++) {
      const el = scroller?.querySelector(`article[data-id="${id}"]`);
      if (el) {
        stick = false;
        // Instant: a smooth scroll can be cut short by images loading or older pages
        // arriving (and doesn't run at all in a background tab). The flash shows where we landed.
        el.scrollIntoView({ block });
        if (block === 'start') scroller.scrollTop -= 28; // room for the divider above it
        flashId = id;
        setTimeout(() => flashId === id && (flashId = null), 1600);
        return;
      }
      if (!hasMore) break;
      await loadOlder();
    }
    draft.error = "Couldn't find the original message.";
  }

  function startEdit(m) {
    editingId = m.id;
    editText = plain(m.content);
    tick().then(() => {
      const ta = scroller?.querySelector('.edit textarea');
      ta?.focus();
      ta?.setSelectionRange(ta.value.length, ta.value.length);
    });
  }

  function cancelEdit() {
    editingId = null;
    editText = '';
  }

  function tooLong(content) {
    if (new TextEncoder().encode(content).length <= 4000) return false;
    draft.error = 'Message too long. Shorten it to 4,000 UTF-8 bytes or less.';
    return true;
  }

  let savingEdit = $state(false);
  async function saveEdit(m) {
    if (savingEdit) return;
    const content = encode(editText.trim(), mentionList);
    if (tooLong(content)) return;
    if (content === m.content) return cancelEdit();
    if (!content && !m.imageUrl) {
      // emptied a text-only message: that's a delete
      cancelEdit();
      confirmDelete = m;
      return;
    }
    savingEdit = true;
    draft.error = '';
    try {
      await onEdit(m.id, content, requestId());
      if (editingId === m.id) cancelEdit();
    } catch (e) {
      draft.error = e.message;
    } finally {
      savingEdit = false;
    }
  }

  function onEditKeydown(e, m) {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      saveEdit(m);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      cancelEdit();
    }
  }

  // Shift-click deletes without asking.
  function askDelete(e, m) {
    if (e.shiftKey) doDelete(m);
    else confirmDelete = m;
  }

  function doDelete(m) {
    confirmDelete = null;
    if (editingId === m.id) cancelEdit();
    if (!onDelete(m.id)) draft.error = 'Not connected; message not deleted.';
  }

  let dragging = $state(false);
  let lightbox = $state(null);
  let scroller;
  let fileInput = $state();
  let stick = true;
  export function followingLatest() { return stick; }
  let lastTyping = 0;

  const isMine = (m) => m.authorId === myId;

  // The first message someone else sent after what you'd read when you opened
  // the channel: the "New" divider goes above it.
  const firstUnreadId = $derived(
    unreadAfter == null ? null : ((messages ?? []).find((m) => m.id > unreadAfter && !isMine(m))?.id ?? null),
  );
  // Unread messages older than the loaded pages (we can't see them yet).
  const unreadBeyond = $derived(unreadAfter != null && hasMore && !!messages?.length && messages[0].id > unreadAfter);
  const unreadCount = $derived(unreadAfter == null ? 0 : (messages ?? []).filter((m) => m.id > unreadAfter && !isMine(m)).length);
  const unreadSince = $derived((messages ?? []).find((m) => m.id === firstUnreadId)?.createdAt);
  let dividerAbove = $state(false); // the divider is scrolled out of view, above
  let barDismissed = $state(false);

  function checkDivider() {
    if (!scroller) return;
    const el = scroller.querySelector('.new-divider');
    dividerAbove = el ? el.getBoundingClientRect().bottom < scroller.getBoundingClientRect().top + 8 : unreadBeyond;
  }
  $effect(() => {
    rows.length;
    firstUnreadId;
    unreadBeyond;
    tick().then(checkDivider);
  });
  $effect(() => {
    channel.id;
    unreadAfter;
    barDismissed = false;
  });

  async function jumpToUnread() {
    for (let i = 0; i < 40 && unreadBeyond; i++) await loadOlder();
    if (firstUnreadId != null) {
      await jumpTo(firstUnreadId, 'start');
    }
  }

  // Group consecutive messages from one author within 5 minutes.
  const rows = $derived(
    (messages ?? []).map((m, i, all) => {
      const prev = all[i - 1];
      const head = !prev || prev.authorId !== m.authorId || m.createdAt - prev.createdAt > 5 * 60_000 || !!m.replyTo ||
        m.id === firstUnreadId;
      return { ...m, head, blocks: m.content ? parseMarkdown(m.content) : [] };
    }),
  );

  // Keep pinned to the bottom when new messages arrive, unless scrolled up.
  $effect(() => {
    rows.length;
    channel.id;
    if (stick) tick().then(() => stick && scrollToBottom()); // re-check: a jump may have started
  });

  function scrollToBottom() {
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  }

  function onScroll() {
    if (!scroller) return; // a late scroll event while the chat is closing
    stick = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 40;
    checkDivider();
  }

  async function loadOlder() {
    const before = scroller.scrollHeight;
    await onLoadOlder();
    await tick();
    if (scroller) scroller.scrollTop += scroller.scrollHeight - before;
  }

  function fileSize(bytes) {
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1048576) return Math.ceil(bytes / 1024) + ' KB';
    return (bytes / 1048576).toFixed(1) + ' MB';
  }

  function setPending(file) {
    if (draft.busy) return;
    if (!perms.upload) {
      draft.error = "You don't have permission to post attachments.";
      return;
    }
    if (!file) return;
    // The server checks the real bytes; this is just a fast hint for the user.
    const video = file.type ? file.type.startsWith('video/') : /\.(mp4|m4v|mov|webm)$/i.test(file.name);
    const image = file.type ? file.type.startsWith('image/') : /\.(png|jpe?g|gif|webp)$/i.test(file.name);
    const fileName = /\.(pdf|txt|md|csv|docx|xlsx|pptx|zip)$/i.test(file.name) ? file.name : '';
    if (!video && !image && !fileName) {
      draft.error = 'Choose an image, video, PDF, TXT, MD, CSV, DOCX, XLSX, PPTX or ZIP file.';
      return;
    }
    const limit = video ? uploadLimits.video : uploadLimits.image;
    if (file.size > limit * 1024 * 1024) {
      draft.error = `${video ? 'Video' : 'File'} is larger than ${limit} MB.`;
      return;
    }
    draft.clearPending();
    draft.error = '';
    draft.pending = { file, fileName, size: file.size, video, preview: fileName ? '' : URL.createObjectURL(file) };
  }

  function onPaste(e) {
    const file = [...(e.clipboardData?.files ?? [])][0];
    if (file) {
      e.preventDefault();
      setPending(file);
    }
  }

  function onDrop(e) {
    e.preventDefault();
    dragging = false;
    const file = e.dataTransfer?.files?.[0];
    if (file) setPending(file);
  }

  async function send() {
    const d = draft;
    const content = encode(d.text.trim(), mentionList);
    if (!perms.send || (!content && !d.pending) || d.busy) return;
    if (tooLong(content)) {
      d.remember();
      return;
    }
    const submit = onSend;
    const replyTo = d.replyingTo?.id ?? 0;
    const signal = d.controller.signal;
    d.busy = true;
    d.error = '';
    try {
      const attachment = d.pending;
      if (attachment && !attachment.url) {
        d.remember();
        d.uploadPct = 0;
        attachment.url = (await api.upload(attachment.file, p => (d.uploadPct = Math.round(p * 100)), signal)).url;
        if (signal.aborted) return;
      }
      const imageUrl = attachment?.url ?? '';
      const prev = d.attempt;
      if (!prev || prev.content !== content || prev.imageUrl !== imageUrl || prev.replyTo !== replyTo) {
        d.attempt = { requestId: requestId(), content, imageUrl, replyTo };
      }
      d.remember();
      await submit(d.attempt);
      d.text = '';
      d.replyingTo = null;
      d.clearPending();
      stick = true;
    } catch (e) {
      d.error = e.message;
    } finally {
      d.busy = false;
      d.uploadPct = null;
    }
  }

  // @mention suggestions while typing "@na" in the composer.
  let suggest = $state(null); // { start, end, items, index }
  function updateSuggest() {
    const ta = composer;
    if (!ta || ta.selectionStart !== ta.selectionEnd) return (suggest = null);
    const caret = ta.selectionStart;
    const m = /(^|[^\p{L}\p{N}_])@([^@\n]{0,32})$/u.exec(draft.text.slice(0, caret));
    if (!m) return (suggest = null);
    const q = m[2].toLowerCase();
    const items = mentionList
      .filter((c) => !(c.kind === 'user' && c.id === me?.id) && c.name.toLowerCase().includes(q))
      .sort((a, b) => b.name.toLowerCase().startsWith(q) - a.name.toLowerCase().startsWith(q)
        || (a.kind === 'role') - (b.kind === 'role') || a.name.localeCompare(b.name))
      .slice(0, 8);
    // Stop suggesting once the typed text has spaces and matches nobody.
    if (!items.length) return (suggest = null);
    suggest = { start: caret - m[2].length - 1, end: caret, items, index: Math.min(suggest?.index ?? 0, items.length - 1) };
  }
  function pickSuggestion(item) {
    const s = suggest;
    if (!s) return;
    const name = item.name;
    draft.text = draft.text.slice(0, s.start) + '@' + name + ' ' + draft.text.slice(s.end);
    suggest = null;
    const pos = s.start + name.length + 2;
    tick().then(() => {
      composer?.focus();
      composer?.setSelectionRange(pos, pos);
    });
  }

  function onKeydown(e) {
    if (draft.busy) return;
    if (suggest) {
      const n = suggest.items.length;
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        suggest.index = (suggest.index + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
        return;
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault();
        pickSuggestion(suggest.items[suggest.index]);
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        suggest = null;
        return;
      }
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      send();
    } else if (e.key === 'Escape' && draft.replyingTo) {
      draft.replyingTo = null;
    } else if (e.key === 'ArrowUp' && !draft.text) {
      // Up in an empty box edits your last message
      const mine = (messages ?? []).findLast((m) => m.authorId === myId);
      if (mine) {
        e.preventDefault();
        startEdit(mine);
      }
    } else if (Date.now() - lastTyping > 3000) {
      lastTyping = Date.now();
      onTyping();
    }
  }

  const expiresSoon = (m) => retentionDays > 0 && Date.now() - m.createdAt > retentionDays * 86_400_000;

  function fmtTime(ms) {
    const d = new Date(ms);
    const today = new Date().toDateString() === d.toDateString();
    const t = d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
    return today ? `Today at ${t}` : `${d.toLocaleDateString()} ${t}`;
  }

</script>

{#snippet edited(m)}<span class="edited" title="Edited {fmtTime(m.editedAt)}"> (edited)</span>{/snippet}

{#snippet inline(nodes)}{#each nodes as n}{#if n.type === 'text'}{n.t}{:else if n.type === 'link'}<a href={n.t} target="_blank" rel="noreferrer noopener">{n.t}</a>{:else if n.type === 'mention'}{@const mm = splitMentions(n.t, me)[0]}<span
  class="mention" class:me={mm.mention?.me} class:role={mm.mention?.role} style:color={mm.mention?.color || null}>{mm.t}</span>{:else if n.type === 'code'}<code>{n.t}</code>{:else if n.type === 'b'}<strong>{@render inline(n.c)}</strong>{:else if n.type === 'i'}<em>{@render inline(n.c)}</em>{:else if n.type === 'u'}<u>{@render inline(n.c)}</u>{:else if n.type === 's'}<s>{@render inline(n.c)}</s>{:else if n.type === 'spoiler'}<span
  class="spoiler" role="button" tabindex="0" title="Spoiler: click to show"
  onclick={(e) => e.currentTarget.classList.add('shown')}
  onkeydown={(e) => (e.key === 'Enter' || e.key === ' ') && e.currentTarget.classList.add('shown')}>{@render inline(n.c)}</span>{/if}{/each}{/snippet}

<section class="chat" aria-label="Messages"
  ondragover={(e) => { e.preventDefault(); dragging = true; }}
  ondragleave={(e) => { if (e.currentTarget === e.target) dragging = false; }}
  ondrop={onDrop}>
  {#if (firstUnreadId != null || unreadBeyond) && dividerAbove && !barDismissed}
    <div class="unread-bar">
      <button class="jump" onclick={jumpToUnread}>
        {unreadCount}{unreadBeyond ? '+' : ''} new message{unreadCount === 1 && !unreadBeyond ? '' : 's'}{unreadSince
          ? ` since ${new Date(unreadSince).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}` : ''}
        <strong>Jump</strong>
      </button>
      <button class="dismiss" onclick={() => { barDismissed = true; onClearUnread(); }}>Mark as read</button>
    </div>
  {/if}
  <div class="messages" bind:this={scroller} onscroll={onScroll}>
    {#if messages === undefined}
      <p class="hint">Loading…</p>
    {:else}
      {#if hasMore}
        <button class="older" onclick={loadOlder}>Load older messages</button>
      {:else}
        {#if channel.parentId}
          <div class="welcome thread-start">
            {#if threadRoot}
              <p class="started">Started from {authorName(threadRoot)}'s message</p>
              <blockquote>{previewText(threadRoot.content) || (threadRoot.imageUrl ? 'An attachment' : '')}</blockquote>
            {:else}
              <p class="started">{threadRoot === null ? 'The message this thread started from was deleted.' : 'The start of this thread.'}</p>
            {/if}
          </div>
        {:else}
        <div class="welcome">
          <h2>{channel.dm ? channel.name : `Welcome to #${channel.name}`}</h2>
          <p>{channel.dm ? `Only you and ${channel.name} can see what's written here.` : 'This is the start of the channel.'} Paste or drop a file to share it.</p>
          {#if retentionDays}<p>Messages and attachments are kept for {retentionDays} days. Pin a message to keep it.</p>{/if}
        </div>
        {/if}
      {/if}
      {#each rows as m (m.id)}
        {#if m.id === firstUnreadId}<div class="new-divider" role="separator"><span>New</span></div>{/if}
        {@const mine = m.authorId === myId}
        {@const who = authorName(m)}
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <article data-id={m.id} class:head={m.head} class:editing={editingId === m.id}
          onpointerup={(e) => e.pointerType === 'touch' && !e.target.closest('button, a, input, textarea, video') && (tappedId = tappedId === m.id ? null : m.id)}
          class:flash={flashId === m.id} class:replying={draft.replyingTo?.id === m.id}
          class:mentions-me={!mine && ((m.replyTo && !m.replyTo.deleted && m.replyTo.authorId === myId) || mentionsMe(m.content, me))}>
          {#if m.replyTo}
            {@const r = m.replyTo}
            {#if r.deleted}
              <div class="reply-ref gone"><span class="spine"></span><Icon name="reply" size={12} /> Original message was deleted</div>
            {:else}
              <button class="reply-ref" onclick={() => jumpTo(r.id)} title="Jump to message">
                <span class="spine"></span>
                <Avatar id={r.authorId} name={r.author} cls="tiny" />
                <strong>@{authorName(r)}</strong>
                <span class="ref-text">{previewText(r.content) || (r.hasImage ? 'Click to see attachment' : '')}</span>
                {#if r.hasImage}<Icon name="image" size={13} />{/if}
              </button>
            {/if}
          {/if}
          {#if m.head}
            <Avatar id={m.authorId} name={m.author} />
            <div class="meta"><strong style:color={colorOf(m.authorId) || null}>{who}</strong> <time>{fmtTime(m.createdAt)}</time>{#if m.pinnedAt}<span
              class="pinned" title="Pinned by {nameOf(m.pinnedBy)}"><Icon name="pin" size={12} /> pinned</span>{/if}</div>
          {/if}
          {#if m.pinnedAt && !m.head}
            <span class="pinned solo" title="Pinned by {nameOf(m.pinnedBy)}"><Icon name="pin" size={12} /> pinned</span>
          {/if}
          {#if editingId === m.id}
            <div class="edit">
              <textarea rows="1" bind:value={editText} readonly={savingEdit} onkeydown={(e) => onEditKeydown(e, m)}
                aria-label="Edit message"></textarea>
              <div class="edit-hint">
                escape to <button class="link" onclick={cancelEdit}>cancel</button> •
                enter to <button class="link" onclick={() => saveEdit(m)}>save</button>
              </div>
            </div>
          {:else if m.content}
            <div class="body">
              {#each m.blocks as b, bi}
                {@const last = bi === m.blocks.length - 1}
                {#if b.type === 'code'}
                  <pre><code>{b.t}</code></pre>{#if last && m.editedAt}{@render edited(m)}{/if}
                {:else if b.type === 'quote'}
                  <blockquote>{@render inline(b.c)}{#if last && m.editedAt}{@render edited(m)}{/if}</blockquote>
                {:else if b.type === 'h'}
                  <div class="h{b.level}">{@render inline(b.c)}{#if last && m.editedAt}{@render edited(m)}{/if}</div>
                {:else}
                  <p>{@render inline(b.c)}{#if last && m.editedAt}{@render edited(m)}{/if}</p>
                {/if}
              {/each}
            </div>
          {/if}
          {#if editingId !== m.id}
            <div class="actions" class:open={picker?.messageId === m.id || tappedId === m.id}>
              {#if perms.react}
                <button class="icon" title="Add reaction" onclick={(e) => openPicker(e, m)}><Icon name="smile-plus" size={16} /></button>
              {/if}
              {#if perms.send}
                <button class="icon" title="Reply" onclick={() => startReply(m)}><Icon name="reply" size={16} /></button>
              {/if}
              {#if onThread && (perms.send || m.thread)}
                <button class="icon" title={m.thread ? 'Open thread' : 'Create thread'} onclick={() => onThread(m)}><Icon name="thread" size={16} /></button>
              {/if}
              {#if perms.pin}
                <button class="icon" title={m.pinnedAt ? 'Unpin' : 'Pin to channel'} onclick={() => togglePin(m)}>
                  <Icon name={m.pinnedAt ? 'pin-off' : 'pin'} size={16} /></button>
              {/if}
              {#if mine}
                <button class="icon" title="Edit" onclick={() => startEdit(m)}><Icon name="pencil" size={16} /></button>
              {/if}
              {#if mine || perms.manage}
                <button class="icon danger" title={mine ? 'Delete (shift-click to skip confirmation)' : `Delete ${who}'s message (shift-click to skip confirmation)`}
                  onclick={(e) => askDelete(e, m)}><Icon name="trash" size={16} /></button>
              {/if}
            </div>
          {/if}
          {#if m.fileName}
            <a class="download" href={m.imageUrl} download={m.fileName} aria-label={'Download ' + m.fileName}>
              <Icon name="download" size={20} />
              <span><bdi>{m.fileName}</bdi><small>{fileSize(m.fileSize)} · Download</small></span>
            </a>
          {:else if m.imageUrl && isVideo(m.imageUrl)}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video class="vid" src={m.imageUrl} controls preload="metadata" playsinline
              onloadedmetadata={() => stick && scrollToBottom()}></video>
          {:else if m.imageUrl}
            <button class="img" onclick={() => (lightbox = m.imageUrl)}>
              <img src={m.imageUrl} alt="attachment from {who}" loading="lazy"
                onload={() => stick && scrollToBottom()} />
            </button>
          {/if}
          {#if editingId !== m.id}
            {#each embedsFor(m.content) as e (e.url)}
              <Embed embed={e} onOpen={(u) => (lightbox = u)} onLoad={() => stick && scrollToBottom()} />
            {/each}
          {/if}
          {#if m.thread && onThread}
            <button class="thread-chip" onclick={() => onThread(m)} title="Open thread">
              <Icon name="thread" size={14} />
              <strong>{m.thread.name}</strong>
              <span>{m.thread.count} message{m.thread.count === 1 ? '' : 's'}{m.thread.lastAt ? ` · ${ago(m.thread.lastAt)}` : ''}</span>
            </button>
          {/if}
          {#if m.reactions?.length}
            <div class="reactions">
              {#each m.reactions as r (r.emoji)}
                <button class="chip" class:mine={r.users.includes(myId)} title={reactionTitle(r)}
                  disabled={!perms.react && !r.users.includes(myId)}
                  onclick={() => toggleReaction(m, r.emoji)}>
                  <span class="e">{r.emoji}</span><span class="n">{r.users.length}</span>
                </button>
              {/each}
              {#if perms.react}
                <button class="chip add" title="Add reaction" onclick={(e) => openPicker(e, m)}>
                  <Icon name="smile-plus" size={15} />
                </button>
              {/if}
            </div>
          {/if}
        </article>
      {/each}
    {/if}
  </div>

  <div class="composer">
    {#if draft.pending}
      <div class="pending">
        {#if draft.pending.fileName}
          <div class="doc"><bdi>{draft.pending.fileName}</bdi><span class="kind">{fileSize(draft.pending.size)}</span></div>
        {:else if draft.pending.video}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video src={draft.pending.preview} muted preload="metadata"></video>
          <span class="kind">{(draft.pending.size / 1048576).toFixed(1)} MB video</span>
        {:else}
          <img src={draft.pending.preview} alt="attachment preview" />
        {/if}
        {#if draft.uploadPct !== null}<div class="progress" style:--p="{draft.uploadPct}%"><span>Uploading {draft.uploadPct}%</span></div>{/if}
        <button class="icon remove" title="Remove" disabled={draft.busy} onclick={() => draft.clearPending()}><Icon name="x" size={14} /></button>
      </div>
    {/if}
    {#if draft.error}<div class="error">{draft.error}</div>{/if}
    {#if draft.replyingTo}
      <div class="replying-bar">
        <span>Replying to <strong>{authorName(draft.replyingTo)}</strong></span>
        <button class="icon" title="Cancel reply (Esc)" disabled={draft.busy} onclick={() => (draft.replyingTo = null)}><Icon name="x" size={14} /></button>
      </div>
    {/if}
    {#if !perms.send}
      <div class="no-send">{channel.dm?.some((p) => p.gone) ? `${channel.name} isn't on this server any more.` : "You don't have permission to send messages in this channel."}</div>
      {#if draft.text}
        <textarea aria-label="Unsent draft" bind:value={draft.text} oninput={() => draft.forget()}></textarea>
      {/if}
    {:else}
    <div class="input-row" class:with-reply={draft.replyingTo}>
      {#if perms.upload}
        <button class="icon" title="Attach a file" disabled={draft.busy} onclick={() => fileInput.click()}><Icon name="paperclip" /></button>
      {/if}
      <input type="file" accept="image/png,image/jpeg,image/gif,image/webp,video/mp4,video/quicktime,video/webm,.mov,.m4v,.txt,.md,.csv,.pdf,.zip,.docx,.xlsx,.pptx" hidden bind:this={fileInput}
        onchange={(e) => { setPending(e.currentTarget.files[0]); e.currentTarget.value = ''; }} />
      <textarea rows="1" bind:this={composer} bind:value={draft.text} onkeydown={onKeydown} onpaste={onPaste}
        oninput={() => { draft.forget(); updateSuggest(); }} onclick={updateSuggest} onblur={() => setTimeout(() => (suggest = null), 150)}
        placeholder={draft.busy ? 'Sending…' : channel.parentId ? 'Reply in thread' : `Message ${channel.dm ? '' : '#'}${channel.name}`} readonly={draft.busy}
        aria-autocomplete="list" aria-controls={suggest ? 'mention-list' : undefined}></textarea>
      {#if suggest}
        <ul class="suggest" id="mention-list" role="listbox" aria-label="Members">
          {#each suggest.items as item, i (item.token)}
            <li role="option" aria-selected={i === suggest.index}>
              <button class:active={i === suggest.index} onmousedown={(e) => { e.preventDefault(); pickSuggestion(item); }}
                onmouseenter={() => (suggest.index = i)}>
                {#if item.kind === 'user'}
                  <Avatar id={item.id} cls="tiny" /> <span style:color={colorOf(item.id) || null}>{item.name}</span>
                {:else}
                  <span class="role-dot" style:background={item.color || null}></span>
                  <span style:color={item.color || null}>@{item.name}</span>
                  <span class="kind">{item.id === 1 ? 'pings everyone' : 'role'}</span>
                {/if}
              </button>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
    {/if}
    <div class="typing">
      {#if typingUsers.length}
        {typingUsers.join(', ')} {typingUsers.length === 1 ? 'is' : 'are'} typing…
      {/if}
    </div>
  </div>

  {#if dragging}<div class="drop">Drop a file to attach</div>{/if}
</section>

{#if picker}
  {@const target = messages?.find((x) => x.id === picker.messageId)}
  <EmojiPicker x={picker.x} y={picker.y} onClose={() => (picker = null)}
    onPick={(emoji) => {
      if (target) {
        const already = target.reactions?.find((r) => r.emoji === emoji)?.users.includes(myId);
        if (!already) toggleReaction(target, emoji);
      }
      picker = null;
    }} />
{/if}

{#if lightbox}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="lightbox" onclick={() => (lightbox = null)}>
    <img src={lightbox} alt="full size attachment" />
    {#if window.hearthDesktop}
      <!-- A new window would be the system browser, which isn't signed in here. -->
      <a href={lightbox} download onclick={(e) => e.stopPropagation()}>Save image</a>
    {:else}
      <a href={lightbox} target="_blank" rel="noreferrer" onclick={(e) => e.stopPropagation()}>Open original</a>
    {/if}
  </div>
{/if}

{#if confirmDelete}
  {@const m = confirmDelete}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="modal-bg" onclick={() => (confirmDelete = null)}>
    <div class="modal" role="dialog" aria-modal="true" tabindex="-1" aria-label="Delete message"
      onclick={(e) => e.stopPropagation()}>
      <h3>Delete message</h3>
      <p>Are you sure? This removes it for everyone and can't be undone.</p>
      <div class="preview">
        <strong>{authorName(m)}</strong> <time>{fmtTime(m.createdAt)}</time>
        {#if m.content}<div class="preview-text">{previewText(m.content)}</div>{/if}
        {#if m.fileName}<p><bdi>{m.fileName}</bdi></p>{:else if m.imageUrl && isVideo(m.imageUrl)}<video src={m.imageUrl} muted preload="metadata"></video>{:else if m.imageUrl}<img src={m.imageUrl} alt="attachment to be deleted" />{/if}
      </div>
      <div class="modal-actions">
        <button onclick={() => (confirmDelete = null)}>Cancel</button>
        <button class="delete" onclick={() => doDelete(m)}>Delete</button>
      </div>
    </div>
  </div>
{/if}

<svelte:window onkeydown={(e) => {
  if (e.key !== 'Escape') return;
  lightbox = null;
  confirmDelete = null;
}} />

<style>
  .chat { position: relative; display: flex; flex-direction: column; min-height: 0; min-width: 0; flex: 1; }
  .messages { flex: 1; overflow-y: auto; padding: 16px 0 8px; }
  .hint { color: var(--text-2); padding: 0 16px; }
  .welcome { padding: 16px; }
  .welcome h2 { margin: 0 0 4px; }
  .welcome p { margin: 0; color: var(--text-2); }
  .older { display: block; margin: 0 auto 12px; }
  .new-divider { display: flex; align-items: center; margin: 8px 16px 4px; border-top: 1px solid var(--danger); height: 0; justify-content: flex-end; }
  .new-divider span { background: var(--danger); color: #fff; font-size: 10px; font-weight: 700; text-transform: uppercase; padding: 1px 6px; border-radius: 0 0 4px 4px; transform: translateY(-1px); margin-top: 8px; }
  .unread-bar { position: absolute; top: 0; left: 12px; right: 12px; z-index: 3; display: flex; align-items: stretch; background: var(--accent); color: #fff; border-radius: 0 0 8px 8px; font-size: 13px; box-shadow: 0 4px 12px rgb(0 0 0 / 0.3); overflow: hidden; }
  .unread-bar button { background: none; color: inherit; border-radius: 0; padding: 5px 12px; }
  .unread-bar .jump { flex: 1; text-align: left; display: flex; gap: 8px; align-items: center; }
  .unread-bar .jump strong { margin-left: auto; }
  .unread-bar button:hover { background: rgb(255 255 255 / 0.12); }
  .unread-bar .dismiss { border-left: 1px solid rgb(255 255 255 / 0.25); font-weight: 600; }
  article { position: relative; }
  .actions {
    position: absolute;
    top: -14px;
    right: 16px;
    display: none;
    background: var(--bg-1);
    border: 1px solid var(--bg-4);
    border-radius: 6px;
    padding: 1px;
    z-index: 1;
  }
  article:hover .actions, .actions.open { display: flex; }
  .pinned.solo { margin-left: 0; }
  .no-send { background: var(--bg-1); color: var(--text-2); border-radius: 10px; padding: 12px 16px; font-size: 14px; }
  .chip:disabled { cursor: default; }
  .pinned { margin-left: 8px; font-size: 11px; color: var(--text-2); display: inline-flex; gap: 3px; align-items: center; }

  /* replies */
  .reply-ref {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    margin: 0 0 2px 20px;
    padding: 0;
    background: none;
    font-size: 13px;
    color: var(--text-2);
    text-align: left;
  }
  .reply-ref strong { color: var(--text-1); font-weight: 600; flex: none; }
  .reply-ref .ref-text { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  button.reply-ref:hover .ref-text, button.reply-ref:hover strong { color: var(--text-0); }
  .reply-ref.gone { font-style: italic; }
  .spine {
    flex: none;
    width: 28px;
    height: 10px;
    margin-top: 8px;
    border-left: 2px solid var(--bg-4);
    border-top: 2px solid var(--bg-4);
    border-top-left-radius: 6px;
  }
  :global(.avatar.tiny) { width: 16px; height: 16px; font-size: 9px; flex: none; }
  article.flash { animation: flash 1.6s ease-out; }
  @keyframes flash { from { background: rgb(109 106 240 / 0.35); } to { background: transparent; } }
  article.replying { background: rgb(109 106 240 / 0.1); box-shadow: inset 2px 0 var(--accent); }
  article.mentions-me { background: rgb(240 178 50 / 0.08); box-shadow: inset 2px 0 var(--warn); }
  .mention { background: rgb(109 106 240 / 0.22); color: #c9c8ff; border-radius: 4px; padding: 0 3px; font-weight: 500; }
  .mention.me { background: rgb(240 178 50 / 0.25); color: #ffd98a; }
  .mention.role:not(.me) { background: rgb(255 255 255 / 0.08); }
  .role-dot { width: 12px; height: 12px; border-radius: 50%; background: var(--text-3); flex: none; }
  .suggest .kind { margin-left: auto; color: var(--text-3); font-size: 12px; }
  .input-row { position: relative; }
  .suggest { position: absolute; left: 0; right: 0; bottom: calc(100% + 6px); margin: 0; padding: 6px; list-style: none;
    background: var(--bg-1); border: 1px solid var(--bg-4); border-radius: 8px; box-shadow: 0 8px 24px rgb(0 0 0 / 0.4); z-index: 5; }
  .suggest button { width: 100%; display: flex; align-items: center; gap: 8px; padding: 6px 8px; border-radius: 6px;
    background: none; color: var(--text-1); text-align: left; }
  .suggest button.active { background: var(--bg-4); color: var(--text-0); }
  .replying-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    background: var(--bg-1);
    border-radius: 10px 10px 0 0;
    padding: 4px 6px 4px 12px;
    font-size: 13px;
    color: var(--text-2);
  }
  .replying-bar strong { color: var(--text-0); }
  .input-row.with-reply { border-top-left-radius: 0; border-top-right-radius: 0; }

  /* reactions */
  .thread-start .started { color: var(--text-2); font-size: 13px; margin: 0 0 6px; }
  .thread-start blockquote { margin: 0; padding: 6px 10px; border-left: 3px solid var(--accent); background: var(--bg-2); border-radius: 4px; color: var(--text-1); white-space: pre-wrap; word-break: break-word; }
  .thread-chip {
    display: flex;
    align-items: center;
    gap: 6px;
    max-width: min(480px, 100%);
    margin: 4px 0 2px;
    padding: 5px 10px;
    border-radius: 6px;
    background: var(--bg-2);
    border-left: 3px solid var(--accent);
    color: var(--text-2);
    font-size: 13px;
    text-align: left;
  }
  .thread-chip strong { color: var(--text-1); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .thread-chip span { white-space: nowrap; }
  .thread-chip:hover { background: var(--bg-3); }
  .reactions { display: flex; flex-wrap: wrap; gap: 4px; margin: 4px 0 2px; }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 8px;
    border-radius: 8px;
    background: var(--bg-3);
    border: 1px solid transparent;
    font-size: 13px;
    line-height: 1.4;
  }
  .chip:hover { border-color: var(--bg-4); background: var(--bg-4); }
  .chip.mine { background: rgb(109 106 240 / 0.2); border-color: var(--accent); }
  .chip .e { font-size: 15px; }
  .chip .n { font-weight: 600; color: var(--text-1); font-variant-numeric: tabular-nums; }
  .chip.add { color: var(--text-2); opacity: 0; }
  article:hover .chip.add { opacity: 1; }
  .actions .icon.danger:hover { color: var(--danger); }
  article.editing { background: rgb(255 255 255 / 0.03); }
  .edit { padding: 4px 0; }
  .edit textarea {
    width: 100%;
    resize: none;
    background: var(--bg-3);
    border: none;
    border-radius: 8px;
    color: var(--text-0);
    font: inherit;
    padding: 8px 10px;
    field-sizing: content;
    max-height: 300px;
    outline: none;
  }
  .edit-hint { font-size: 12px; color: var(--text-2); margin-top: 4px; }
  .link { background: none; padding: 0; color: var(--link); font-size: 12px; }
  .link:hover { text-decoration: underline; }
  .edited { font-size: 11px; color: var(--text-3); margin-left: 4px; }
  .modal-bg {
    position: fixed;
    inset: 0;
    z-index: 15;
    background: rgb(0 0 0 / 0.6);
    display: grid;
    place-items: center;
  }
  .modal {
    width: min(440px, 92vw);
    background: var(--bg-2);
    border-radius: 10px;
    padding: 20px;
    box-shadow: 0 10px 40px rgb(0 0 0 / 0.5);
  }
  .modal h3 { margin: 0 0 6px; color: var(--text-0); }
  .modal p { margin: 0 0 12px; color: var(--text-2); font-size: 14px; }
  .preview {
    background: var(--bg-1);
    border-radius: 8px;
    padding: 10px 12px;
    font-size: 14px;
    max-height: 240px;
    overflow: hidden;
  }
  .preview time { color: var(--text-3); font-size: 12px; margin-left: 6px; }
  .preview-text { white-space: pre-wrap; word-wrap: break-word; margin-top: 2px; }
  .preview img, .preview video { max-height: 120px; max-width: 100%; border-radius: 6px; margin-top: 6px; display: block; }
  .modal-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 16px; }
  .modal-actions .delete { background: var(--danger); font-weight: 600; }
  article {
    display: grid;
    grid-template-columns: 56px minmax(0, 1fr); /* wide embeds shrink instead of widening the page */
    padding: 1px 16px;
  }
  article:hover { background: rgb(255 255 255 / 0.02); }
  article.head { margin-top: 14px; }
  article > :global(.avatar) { grid-row: span 3; width: 40px; height: 40px; font-size: 16px; }
  article > :not(:global(.avatar), .reply-ref) { grid-column: 2; }
  article > :global(.embed) { grid-column: 2; }
  .meta strong { color: var(--text-0); }
  .meta time { color: var(--text-3); font-size: 12px; margin-left: 6px; }
  article p { margin: 2px 0; white-space: pre-wrap; word-wrap: break-word; line-height: 1.4; }
  .body { min-width: 0; }
  .body :is(p, blockquote, .h1, .h2, .h3) { white-space: pre-wrap; word-wrap: break-word; }
  .body code { font-family: ui-monospace, Consolas, monospace; font-size: 0.88em; background: var(--bg-1); border-radius: 4px; padding: 1px 4px; }
  .body pre { margin: 4px 0; padding: 8px 10px; background: var(--bg-1); border: 1px solid var(--bg-4); border-radius: 6px; overflow-x: auto; max-width: 100%; }
  .body pre code { background: none; padding: 0; font-size: 13px; white-space: pre; line-height: 1.45; }
  .body blockquote { margin: 2px 0; padding: 0 0 0 10px; border-left: 4px solid var(--bg-4); line-height: 1.4; }
  .body .h1 { font-size: 1.5em; font-weight: 700; margin: 6px 0 2px; line-height: 1.25; }
  .body .h2 { font-size: 1.25em; font-weight: 700; margin: 6px 0 2px; line-height: 1.25; }
  .body .h3 { font-size: 1.08em; font-weight: 700; margin: 4px 0 2px; }
  .spoiler { background: var(--text-3); color: transparent; border-radius: 4px; padding: 0 2px; cursor: pointer; transition: background 0.1s; }
  .spoiler :global(*) { visibility: hidden; }
  .spoiler:global(.shown) { background: var(--bg-3); color: inherit; cursor: auto; }
  .spoiler:global(.shown) :global(*) { visibility: visible; }
  article p a { color: var(--link); }
  .download {
    display: inline-flex; align-items: center; gap: 12px; margin-top: 5px; padding: 10px 14px;
    max-width: min(100%, 400px); border-radius: 8px; background: var(--bg-1); color: var(--text-0);
    text-decoration: none; overflow-wrap: anywhere;
  }
  .download:hover bdi { text-decoration: underline; }
  .download small { display: block; margin-top: 3px; color: var(--text-2); }
  .pending .doc { max-width: min(60vw, 360px); padding: 4px 32px 8px 4px; overflow-wrap: anywhere; }
  .img { background: none; padding: 0; margin: 4px 0; justify-self: start; border-radius: 8px; overflow: hidden; }
  .img img { display: block; max-width: min(420px, 100%); max-height: 320px; object-fit: contain; }
  .composer { padding: 0 16px 4px; }
  .input-row {
    display: flex;
    align-items: flex-start;
    gap: 6px;
    background: var(--bg-3);
    border-radius: 10px;
    padding: 6px;
  }
  textarea {
    flex: 1;
    resize: none;
    background: none;
    border: none;
    color: var(--text-0);
    font: inherit;
    padding: 6px 4px;
    max-height: 200px;
    field-sizing: content;
    outline: none;
  }
  .pending {
    position: relative;
    display: inline-block;
    background: var(--bg-3);
    padding: 8px;
    border-radius: 10px 10px 0 0;
  }
  .pending img, .pending video { max-height: 120px; max-width: 200px; border-radius: 6px; display: block; }
  .pending .kind { display: block; font-size: 11px; color: var(--text-3); margin-top: 4px; }
  .pending .progress { position: absolute; left: 0; right: 0; bottom: 0; height: 18px; border-radius: 0 0 6px 6px; overflow: hidden;
    background: linear-gradient(90deg, var(--accent) var(--p), rgb(0 0 0 / 0.6) var(--p)); font-size: 11px; color: #fff; display: grid; place-items: center; }
  article .vid { display: block; max-width: min(480px, 100%); max-height: 360px; border-radius: 8px; margin-top: 4px; background: #000; }
  .pending .remove { position: absolute; top: 2px; right: 2px; background: var(--bg-1); }
  .error { color: var(--danger); font-size: 13px; padding: 4px 0; }
  .typing { height: 18px; font-size: 12px; color: var(--text-2); padding: 2px 4px; }
  .drop {
    position: absolute;
    inset: 8px;
    border: 2px dashed var(--accent);
    border-radius: 12px;
    background: rgb(20 22 40 / 0.85);
    display: grid;
    place-items: center;
    font-size: 20px;
    pointer-events: none;
  }
  .lightbox {
    position: fixed;
    inset: 0;
    background: rgb(0 0 0 / 0.85);
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
    z-index: 10;
  }
  .lightbox img { max-width: 90vw; max-height: 85vh; }
  .lightbox a { color: var(--text-1); font-size: 14px; }
  @media (hover: none) {
    article:hover .actions:not(.open) { display: none; }
    .actions .icon { padding: 8px; }
  }
</style>
