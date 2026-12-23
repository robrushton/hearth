<script>
  import Avatar from './Avatar.svelte';
  import { nameOf, byName } from '../lib/directory.svelte.js';
  import Icon from './Icon.svelte';
  import VoiceStats from './VoiceStats.svelte';
  import { isUnread, showsUnread } from '../lib/unread.js';

  let {
    serverName, channels, selectedId, voiceMembers, voiceSharing, voice, me, connected, colorOf, canCreate, canSettings,
    notify = { muted: false, level: 'mentions' }, desktopApp = false, onNotify,
    canMove = false, serverMutedIds = [], onMove,
    categories = [], onLayout, onCategory, openThreadId = null,
    dms = null, // a snippet: the direct messages section
    onSelect, onWatch, onVolumeMenu, onCreate, onDelete, onSettings, onAccount, onVoiceSettings, onSoundboard,
  } = $props();

  // Inside the call, LiveKit is the freshest source; elsewhere use the server's view.
  function isSharing(channelId, id) {
    if (voice.channelId === channelId) {
      const p = voice.participants.find((p) => p.identity === id);
      if (p) return p.sharing;
    }
    return (voiceSharing[channelId] ?? []).includes(id);
  }

  const top = $derived(channels.filter((c) => !c.parentId)); // threads show under their channel
  // Channels with no category first, then each category in order. Channels
  // arrive sorted by position.
  const groups = $derived([
    { cat: null, channels: top.filter((c) => !categories.some((k) => k.id === c.categoryId)) },
    ...categories.map((cat) => ({ cat, channels: top.filter((c) => c.categoryId === cat.id) })),
  ].filter((g) => g.cat ? g.channels.length || canCreate : g.channels.length));

  // Collapsed categories, remembered on this device.
  const COLLAPSED = 'hearth.collapsedCategories';
  let collapsed = $state(new Set(JSON.parse(localStorage.getItem(COLLAPSED) ?? '[]')));
  function toggleCollapsed(id) {
    const next = new Set(collapsed);
    next.has(id) ? next.delete(id) : next.add(id);
    collapsed = next;
    localStorage.setItem(COLLAPSED, JSON.stringify([...next]));
  }
  // A collapsed category still shows the open channel and your voice channel.
  const shown = (g) => !g.cat || !collapsed.has(g.cat.id) ? g.channels
    : g.channels.filter((c) => c.id === selectedId || c.id === voice.channelId);

  // Managers drag channels and categories into a new order.
  let dragItem = $state(null); // { type: 'channel' | 'category', id }
  let dropAt = $state(null); // { where: 'before' | 'after' | 'into', channel?, cat? }

  function overChannel(e, ch) {
    if (!dragItem) return;
    if (dragItem.type === 'channel' && dragItem.id !== ch.id) {
      e.preventDefault();
      const r = e.currentTarget.getBoundingClientRect();
      dropAt = { where: e.clientY < r.top + r.height / 2 ? 'before' : 'after', channel: ch.id };
    }
  }
  function overCategory(e, cat) {
    if (!dragItem) return;
    if (dragItem.type === 'channel') {
      e.preventDefault();
      dropAt = { where: 'into', cat: cat?.id ?? 0 };
    } else if (dragItem.type === 'category' && cat && dragItem.id !== cat.id) {
      e.preventDefault();
      const r = e.currentTarget.getBoundingClientRect();
      dropAt = { where: e.clientY < r.top + r.height / 2 ? 'before' : 'after', cat: cat.id };
    }
  }
  function drop(e) {
    e.preventDefault();
    const item = dragItem, at = dropAt;
    dragItem = dropAt = null;
    if (!item || !at) return;
    const cats = categories.map((c) => c.id);
    const list = groups.flatMap((g) => g.channels.map((c) => ({ id: c.id, categoryId: g.cat?.id ?? 0 })));
    if (item.type === 'channel') {
      const from = list.findIndex((c) => c.id === item.id);
      const [moving] = list.splice(from, 1);
      if (at.where === 'into') {
        // first in that category (or in the no-category group at the top)
        moving.categoryId = at.cat;
        const i = list.findIndex((c) => c.categoryId === at.cat);
        const before = i >= 0 ? i : at.cat === 0 ? 0 : list.findIndex((c) => cats.indexOf(c.categoryId) > cats.indexOf(at.cat));
        list.splice(before < 0 ? list.length : before, 0, moving);
      } else {
        const j = list.findIndex((c) => c.id === at.channel);
        moving.categoryId = list[j].categoryId;
        list.splice(at.where === 'before' ? j : j + 1, 0, moving);
      }
    } else {
      cats.splice(cats.indexOf(item.id), 1);
      const j = cats.indexOf(at.cat);
      cats.splice(at.where === 'before' ? j : j + 1, 0, item.id);
    }
    onLayout({ categories: cats, channels: list });
  }
  const endDrag = () => (dragItem = dropAt = null);

  // Naming a category: { id } to rename, { id: 'new' } to add one.
  let naming = $state(null);
  let nameText = $state('');
  function startNaming(id, current = '') {
    naming = { id };
    nameText = current;
  }
  function saveName() {
    if (!naming) return; // Enter saved already; this is the blur that follows
    const name = nameText.trim();
    const id = naming?.id;
    naming = null;
    if (!name) return;
    if (id === 'new') onCategory('create', null, name);
    else if (name !== categories.find((c) => c.id === id)?.name) onCategory('rename', id, name);
  }
  const focusSelect = (el) => {
    el.focus();
    el.select();
  };
  // New channel from a category's +: voice if that category only has voice channels.
  const kindFor = (g) => (g.channels.length && g.channels.every((c) => c.kind === 'voice') ? 'voice' : 'text');
  const currentVoice = $derived(channels.find((c) => c.id === voice.channelId));
  // Connection info popup: shown while hovered, or kept open by a click.
  let statsHover = $state(false);
  let statsPinned = $state(false);
  const showStats = $derived(statsHover || statsPinned);

  // Notifications menu (bell in the header).
  let notifyOpen = $state(false);
  let browserPerm = $state(typeof Notification === 'undefined' ? 'unsupported' : Notification.permission);
  async function askBrowserPerm() {
    browserPerm = await Notification.requestPermission();
  }
  const LEVELS = [
    ['all', 'All messages'],
    ['mentions', 'Only @mentions'],
    ['none', 'Nothing'],
  ];

  // Moderators drag people from one voice channel onto another.
  let dragging = $state(null); // { id, from }
  let dropTarget = $state(null);

  function micOff(channelId, id) {
    if (voice.channelId !== channelId) return false;
    return voice.participants.find((p) => p.identity === id)?.micOff ?? false;
  }
</script>

{#snippet textRow(ch)}
  {@const unread = showsUnread(ch, notify.muted) && ch.id !== selectedId}
  {@const mentions = isUnread(ch) && ch.id !== selectedId ? ch.mentions ?? 0 : 0}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="row" class:unread class:muted={ch.muted || notify.muted}
    class:drop-before={dropAt?.channel === ch.id && dropAt.where === 'before'} class:drop-after={dropAt?.channel === ch.id && dropAt.where === 'after'}
    draggable={canCreate} ondragstart={(e) => { dragItem = { type: 'channel', id: ch.id }; e.dataTransfer.effectAllowed = 'move'; }}
    ondragend={endDrag} ondragover={(e) => overChannel(e, ch)} ondrop={drop}>
    <button class="channel" class:active={ch.id === selectedId} class:unread onclick={() => onSelect(ch)}
      aria-label={unread || mentions ? `${ch.name}${unread ? ', unread' : ''}${mentions ? `, ${mentions} mention${mentions === 1 ? '' : 's'}` : ''}${ch.muted ? ', muted' : ''}` : ch.muted ? `${ch.name}, muted` : undefined}>
      <Icon name="hash" size={16} /> <span class="cname">{ch.name}</span>
      {#if ch.private}<span class="lock" title="Private channel"><Icon name="lock" size={12} /></span>{/if}
      {#if ch.muted}<span class="lock" title="Muted"><Icon name="bell-off" size={12} /></span>{/if}
      {#if mentions}<span class="badge" title="{mentions} mention{mentions === 1 ? '' : 's'}">{mentions > 99 ? '99+' : mentions}</span>{/if}
    </button>
    {#if canCreate}
      <button class="icon del" title="Delete #{ch.name}" aria-label="Delete #{ch.name}" onclick={() => onDelete(ch)}><Icon name="trash" size={14} /></button>
    {/if}
  </div>
  <!-- Threads with something unread, and the open one. -->
  {#each channels.filter((t) => t.parentId === ch.id && (t.id === openThreadId || showsUnread(t, notify.muted))) as t (t.id)}
    {@const tUnread = showsUnread(t, notify.muted) && t.id !== openThreadId}
    {@const tMentions = isUnread(t) && t.id !== openThreadId ? t.mentions ?? 0 : 0}
    <div class="row thread-row">
      <button class="channel" class:active={t.id === openThreadId} class:unread={tUnread} onclick={() => onSelect(t)}
        aria-label="Thread {t.name}{tUnread ? ', unread' : ''}">
        <Icon name="thread" size={14} /> <span class="cname">{t.name}</span>
        {#if tMentions}<span class="badge">{tMentions > 99 ? '99+' : tMentions}</span>{/if}
      </button>
      {#if canCreate}
        <button class="icon del" title="Delete thread {t.name}" aria-label="Delete thread {t.name}" onclick={() => onDelete(t)}><Icon name="trash" size={14} /></button>
      {/if}
    </div>
  {/each}
{/snippet}

{#snippet voiceRow(ch)}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="row" class:drop={dropTarget === ch.id}
    class:drop-before={dropAt?.channel === ch.id && dropAt.where === 'before'} class:drop-after={dropAt?.channel === ch.id && dropAt.where === 'after'}
    draggable={canCreate} ondragstart={(e) => { if (e.target !== e.currentTarget) return; dragItem = { type: 'channel', id: ch.id }; e.dataTransfer.effectAllowed = 'move'; }}
    ondragover={(e) => { if (dragging && dragging.from !== ch.id) { e.preventDefault(); dropTarget = ch.id; } else overChannel(e, ch); }}
    ondragleave={() => dropTarget === ch.id && (dropTarget = null)}
    ondrop={(e) => { e.preventDefault(); if (dragging) { if (dragging.from !== ch.id) onMove(dragging.id, ch.id); dragging = dropTarget = null; } else drop(e); }}
    ondragend={endDrag}>
    <button class="channel" class:active={ch.id === selectedId} onclick={() => onSelect(ch)}>
      <Icon name="speaker" size={16} /> <span class="cname">{ch.name}</span>
      {#if ch.private}<span class="lock" title="Private channel"><Icon name="lock" size={12} /></span>{/if}
    </button>
    {#if canCreate}
      <button class="icon del" title="Delete {ch.name}" aria-label="Delete {ch.name}" onclick={() => onDelete(ch)}><Icon name="trash" size={14} /></button>
    {/if}
  </div>
  {#each byName(voiceMembers[ch.id] ?? []) as id (id)}
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div class="member" data-voice-user={id} class:speaking={voice.channelId === ch.id && voice.speaking.includes(id)}
      oncontextmenu={(e) => { if (id !== me.id) { e.preventDefault(); onVolumeMenu({ id, x: e.clientX, y: e.clientY }); } }}
      draggable={canMove && id !== me.id}
      ondragstart={(e) => { e.stopPropagation(); dragging = { id, from: ch.id }; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', nameOf(id)); }}
      ondragend={() => (dragging = dropTarget = null)}
      title={id !== me.id ? (canMove ? 'Right-click for volume and moderation; drag to another voice channel' : 'Right-click for volume') : undefined}>
      <Avatar {id} />
      <span class="name" style:color={colorOf(id) || null}>{nameOf(id)}</span>
      <span class="badges">
        {#if serverMutedIds.includes(id)}
          <span class="server-muted" title="Server muted"><Icon name="mic-off" size={13} /></span>
        {/if}
        {#if id !== me.id && voice.volumeOf(id).voice === 0}
          <span class="muted" title="You set {nameOf(id)} to 0%"><Icon name="volume-x" size={13} /></span>
        {/if}
        {#if isSharing(ch.id, id)}
          <button class="live live-btn" onclick={() => onWatch(ch, id)}
            title={voice.channelId === ch.id ? `Watch ${nameOf(id)}'s stream` : `Join ${ch.name} and watch ${nameOf(id)}'s stream`}>LIVE</button>
        {/if}
        {#if micOff(ch.id, id)}<span class="muted" title="Muted"><Icon name="mic-off" size={13} /></span>{/if}
      </span>
    </div>
  {/each}
{/snippet}

<aside class="sidebar">
  <header>
    <span class="brand" title={serverName}><span class="name">{serverName}</span></span>
    <span class="dot" class:on={connected} title={connected ? 'Connected' : 'Reconnecting…'}></span>
    <button class="icon settings" class:muted-server={notify.muted} title="Notifications" aria-expanded={notifyOpen}
      onclick={() => (notifyOpen = !notifyOpen)}><Icon name={notify.muted || notify.level === 'none' ? 'bell-off' : 'bell'} size={16} /></button>
    {#if canSettings}
      <button class="icon settings" title={me.serverUpdate ? `Server settings (update available: Hearth ${me.serverUpdate.version})` : 'Server settings'} onclick={onSettings}>
        <Icon name="settings" size={16} />{#if me.serverUpdate}<span class="update-dot"></span>{/if}</button>
    {/if}
  </header>
  {#if notifyOpen}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div class="menu-bg" onclick={() => (notifyOpen = false)}></div>
    <div class="notify-menu" role="dialog" aria-label="Notifications for {serverName}">
      <label class="check"><input type="checkbox" checked={notify.muted} onchange={(e) => onNotify({ muted: e.currentTarget.checked })} />
        Mute {serverName}</label>
      <p class="hint">Muted: no unread marks and no sounds or pop-ups. @mention counts still show.</p>
      <div class="group" role="radiogroup" aria-label="Notify me for">
        <span class="label">Notify me for</span>
        {#each LEVELS as [value, text] (value)}
          <label class="radio"><input type="radio" name="notify-level" {value} checked={notify.level === value}
            disabled={notify.muted} onchange={() => onNotify({ level: value })} /> {text}</label>
        {/each}
      </div>
      <p class="hint">A sound{desktopApp ? ' and a Windows notification' : ''} when you're not looking at that channel. Mute a single channel with the bell above its messages.</p>
      {#if !desktopApp && browserPerm !== 'unsupported' && browserPerm !== 'granted'}
        {#if browserPerm === 'denied'}
          <p class="hint">This browser blocks notifications from this site; allow them in its site settings to get pop-ups.</p>
        {:else}
          <button class="allow" onclick={askBrowserPerm}>Show browser notifications too</button>
        {/if}
      {/if}
    </div>
  {/if}

  <nav ondragover={(e) => dragItem && e.preventDefault()} ondrop={drop}>
    {@render dms?.()}
    {#if dragItem?.type === 'channel' && !groups.some((g) => !g.cat)}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="nocat-drop" class:on={dropAt?.where === 'into' && dropAt.cat === 0}
        ondragover={(e) => overCategory(e, null)} ondrop={drop}>No category</div>
    {/if}
    {#each groups as g (g.cat?.id ?? 0)}
      {#if g.cat}
        {@const cat = g.cat}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="section" class:collapsed={collapsed.has(cat.id)}
          class:drop-into={dropAt?.where === 'into' && dropAt.cat === cat.id}
          class:drop-before={dropAt?.cat === cat.id && dropAt.where === 'before' && dragItem?.type === 'category'}
          class:drop-after={dropAt?.cat === cat.id && dropAt.where === 'after' && dragItem?.type === 'category'}
          draggable={canCreate && naming?.id !== cat.id}
          ondragstart={(e) => { dragItem = { type: 'category', id: cat.id }; e.dataTransfer.effectAllowed = 'move'; }}
          ondragend={endDrag} ondragover={(e) => overCategory(e, cat)} ondrop={drop}>
          {#if naming?.id === cat.id}
            <input class="cat-name" bind:value={nameText} maxlength="40" use:focusSelect aria-label="Category name"
              onkeydown={(e) => { if (e.key === 'Enter') saveName(); else if (e.key === 'Escape') naming = null; }} onblur={saveName} />
          {:else}
            <button class="cat" onclick={() => toggleCollapsed(cat.id)} aria-expanded={!collapsed.has(cat.id)}
              ondblclick={() => canCreate && startNaming(cat.id, cat.name)}>
              <span class="chev"><Icon name="chevron-down" size={12} /></span><span class="cat-label">{cat.name}</span>
            </button>
            {#if canCreate}
              <span class="cat-tools">
                <button class="icon" title="Rename category" onclick={() => startNaming(cat.id, cat.name)}><Icon name="pencil" size={13} /></button>
                <button class="icon" title="Delete category (its channels stay)" onclick={() => onCategory('delete', cat.id, cat.name)}><Icon name="trash" size={13} /></button>
                <button class="icon" title="Create channel in {cat.name}" onclick={() => onCreate(kindFor(g), cat.id)}><Icon name="plus" size={14} /></button>
              </span>
            {/if}
          {/if}
        </div>
      {/if}
      {#each shown(g) as ch (ch.id)}
        {#if ch.kind === 'text'}{@render textRow(ch)}{:else}{@render voiceRow(ch)}{/if}
      {/each}
    {/each}
    {#if canCreate}
      <div class="add-row">
        {#if naming?.id === 'new'}
          <input class="cat-name" bind:value={nameText} maxlength="40" placeholder="New category" use:focusSelect aria-label="New category name"
            onkeydown={(e) => { if (e.key === 'Enter') saveName(); else if (e.key === 'Escape') naming = null; }} onblur={saveName} />
        {:else}
          <button class="add" onclick={() => onCreate('text', 0)}><Icon name="plus" size={13} /> Channel</button>
          <button class="add" onclick={() => startNaming('new')}><Icon name="plus" size={13} /> Category</button>
        {/if}
      </div>
    {/if}
  </nav>

  {#if voice.channelId !== null}
    <div class="voice-panel">
      {#if showStats && voice.status === 'connected'}<VoiceStats {voice} />{/if}
      <div class="voice-status">
        <strong class:connecting={voice.status !== 'connected'}>
          {voice.status === 'connected' ? 'Voice Connected' : 'Connecting…'}
          {#if voice.status === 'connected'}
            <button class="info" aria-label="Connection info" aria-expanded={showStats}
              onmouseenter={() => (statsHover = true)} onmouseleave={() => (statsHover = false)}
              onblur={() => (statsPinned = false)} onclick={() => (statsPinned = !statsPinned)}><Icon name="info" size={13} /></button>
          {/if}
          {#if voice.pushToTalk}
            <span class="ptt" class:on={voice.talking} title="Push to talk">{voice.talking ? 'Talking' : 'PTT'}</span>
          {/if}
          {#if serverMutedIds.includes(me.id)}
            <span class="ptt muted-tag" title="A moderator muted you on this server; they can unmute you">Server muted</span>
          {/if}
        </strong>
        <button class="link" onclick={() => currentVoice && onSelect(currentVoice)}>{currentVoice?.name ?? ''}</button>
      </div>
      <button class="icon" class:danger={voice.camera}
        title={voice.camera ? 'Turn off camera' : voice.canStream ? 'Turn on camera' : "You don't have permission to use your camera"}
        disabled={voice.status !== 'connected' || (!voice.camera && !voice.canStream)} onclick={() => voice.toggleCamera()}>
        <Icon name={voice.camera ? 'camera-off' : 'camera'} />
      </button>
      <button class="icon" class:danger={voice.sharing}
        title={voice.sharing ? 'Stop sharing' : voice.canStream ? 'Share screen' : "You don't have permission to share your screen"}
        disabled={voice.status !== 'connected' || (!voice.sharing && !voice.canStream)} onclick={() => voice.toggleScreenShare()}>
        <Icon name="screen" />
      </button>
      <button class="icon" title="Soundboard" data-soundboard-toggle disabled={voice.status !== 'connected'}
        onclick={(e) => onSoundboard?.(e.currentTarget.getBoundingClientRect())}><Icon name="soundboard" /></button>
      <button class="icon" title="Disconnect" onclick={() => voice.leave()}><Icon name="hangup" /></button>
    </div>
  {/if}

  <div class="user-panel">
    <button class="me" title="Account: change name, log out" onclick={onAccount}>
      <Avatar id={me.id} name={me.name} url={me.avatar ?? ''} />
      <span class="name" style:color={colorOf(me.id) || null}>{me.name}</span>
    </button>
    <button class="icon" class:danger={voice.muted || voice.deafened}
      title={!voice.canSpeak ? "You don't have permission to speak" : voice.muted ? 'Unmute' : 'Mute'}
      onclick={() => voice.toggleMute()}>
      <Icon name={voice.muted || voice.deafened ? 'mic-off' : 'mic'} />
    </button>
    <button class="icon" class:danger={voice.deafened} title={voice.deafened ? 'Undeafen' : 'Deafen'}
      onclick={() => voice.toggleDeafen()}>
      <Icon name={voice.deafened ? 'headphones-off' : 'headphones'} />
    </button>
    <button class="icon" title="Voice settings: push to talk and keybinds" onclick={onVoiceSettings}>
      <Icon name="keyboard" />
    </button>
  </div>
</aside>

<style>
  .brand { display: flex; align-items: center; gap: 8px; min-width: 0; }
  .brand .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .settings { margin-left: 6px; position: relative; }
  .update-dot { position: absolute; top: 1px; right: 1px; width: 8px; height: 8px; border-radius: 50%; background: var(--ok); }
  header .dot { margin-left: auto; flex: none; }
  header .settings { flex: none; }
  .lock { margin-left: auto; color: var(--text-3); display: flex; }
  .me {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    background: none;
    padding: 4px;
    margin: -4px 0 -4px -4px;
    border-radius: 6px;
    text-align: left;
    color: var(--text-0);
  }
  .me:hover { background: var(--bg-3); }
  .me .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sidebar {
    position: relative;
    background: var(--bg-1);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  header {
    height: 48px;
    padding: 0 16px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-weight: 700;
    border-bottom: 1px solid var(--border);
  }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--danger); }
  .dot.on { background: var(--ok); }
  nav { flex: 1; overflow-y: auto; padding: 8px; }
  .section {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin: 16px 4px 4px 8px;
    font-size: 12px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-2);
    font-weight: 600;
  }
  .channel {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-radius: 6px;
    background: none;
    color: var(--text-2);
    text-align: left;
    font-weight: 500;
  }
  .channel:hover { background: var(--bg-3); color: var(--text-1); }
  .cname { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .row { position: relative; }
  .row.drop-before::after, .row.drop-after::after, .section.drop-before::after, .section.drop-after::after {
    content: ''; position: absolute; left: 4px; right: 4px; height: 2px; background: var(--accent); border-radius: 1px; pointer-events: none; }
  .row.drop-before::after, .section.drop-before::after { top: -1px; }
  .row.drop-after::after, .section.drop-after::after { bottom: -1px; }
  .row[draggable='true'] { cursor: default; }
  .section { position: relative; gap: 4px; }
  .section.drop-into { background: var(--bg-3); border-radius: 4px; outline: 1px dashed var(--accent); }
  .cat { flex: 1; min-width: 0; display: flex; align-items: center; gap: 2px; background: none; padding: 0; color: inherit;
    font: inherit; text-transform: inherit; letter-spacing: inherit; text-align: left; }
  .cat:hover { color: var(--text-0); }
  .cat-label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chev { display: inline-flex; transition: transform 0.12s; margin-left: -4px; }
  .section.collapsed .chev { transform: rotate(-90deg); }
  .cat-tools { display: flex; align-items: center; }
  .cat-tools .icon:not(:last-child) { opacity: 0; }
  .section:hover .cat-tools .icon, .cat-tools .icon:focus-visible { opacity: 1; }
  .cat-name { flex: 1; min-width: 0; font-size: 12px; padding: 3px 6px; background: var(--bg-1); color: var(--text-0); border: 1px solid var(--accent); border-radius: 4px; }
  .nocat-drop { margin: 4px; padding: 6px 8px; font-size: 12px; color: var(--text-3); border: 1px dashed var(--bg-4); border-radius: 6px; text-align: center; }
  .nocat-drop.on { border-color: var(--accent); color: var(--text-1); }
  .add-row { display: flex; gap: 6px; margin: 14px 4px 4px; }
  .add { flex: 1; display: flex; align-items: center; justify-content: center; gap: 4px; font-size: 12px; padding: 4px 6px; background: none; color: var(--text-3); border: 1px dashed var(--bg-4); border-radius: 6px; }
  .add:hover { color: var(--text-1); border-color: var(--text-3); }
  .row.drop .channel { background: var(--bg-4); outline: 2px dashed var(--accent); }
  .server-muted { color: var(--danger); display: inline-flex; }
  .member[draggable='true'] { cursor: grab; }
  /* Unread: brighter name and a small mark on the left edge. */
  .channel.unread { color: var(--text-0); font-weight: 600; }
  .row.muted .channel:not(.active) { opacity: 0.55; }
  .muted-server { color: var(--text-3); }
  .menu-bg { position: fixed; inset: 0; z-index: 20; }
  .notify-menu { position: absolute; top: 48px; left: 8px; right: 8px; z-index: 21; background: var(--bg-1); border: 1px solid var(--bg-4);
    border-radius: 8px; padding: 12px; box-shadow: 0 8px 24px rgb(0 0 0 / 0.45); display: flex; flex-direction: column; gap: 8px; font-size: 14px; }
  .notify-menu .hint { margin: 0; color: var(--text-2); font-size: 12px; }
  .notify-menu .group { display: flex; flex-direction: column; gap: 4px; }
  .notify-menu .label { color: var(--text-2); font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; font-weight: 600; }
  .notify-menu label { display: flex; align-items: center; gap: 8px; cursor: pointer; color: var(--text-1); }
  .notify-menu .allow { align-self: flex-start; }
  .badge { margin-left: auto; min-width: 16px; height: 16px; padding: 0 5px; box-sizing: border-box; border-radius: 8px; background: var(--danger); color: #fff; font-size: 11px; font-weight: 700; line-height: 16px; text-align: center; flex: none; }
  .row:has(.del):hover .badge { visibility: hidden; }
  .row.unread::before { content: ''; position: absolute; left: -8px; top: 50%; width: 4px; height: 8px; border-radius: 0 4px 4px 0; background: var(--text-0); transform: translateY(-50%); }
  .row:has(.del) .channel { padding-right: 30px; }
  .del { position: absolute; right: 4px; top: 50%; transform: translateY(-50%); padding: 4px; color: var(--text-3); opacity: 0; }
  .row:hover .del, .del:focus-visible { opacity: 1; }
  .del:hover { color: var(--danger); }
  .channel.active { background: var(--bg-4); color: var(--text-0); }
  .member {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 8px 3px 30px;
    font-size: 14px;
    color: var(--text-2);
  }
  .member :global(.avatar) { width: 22px; height: 22px; font-size: 11px; }
  .member.speaking :global(.avatar) { box-shadow: 0 0 0 2px var(--ok); }
  .member.speaking .name { color: var(--text-0); }
  .member .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .badges { margin-left: auto; display: flex; align-items: center; gap: 6px; }
  .muted { color: var(--danger); display: flex; }
  .live-btn { border: none; cursor: pointer; font-family: inherit; transition: filter 0.1s, transform 0.1s; }
  .live-btn:hover { filter: brightness(1.15); transform: scale(1.08); }
  .thread-row { padding-left: 18px; }
  .thread-row .channel { font-size: 13px; }
  .voice-panel {
    position: relative;
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 8px;
    border-top: 1px solid var(--border);
    background: var(--bg-0);
  }
  .voice-status { flex: 1; display: flex; flex-direction: column; min-width: 0; }
  .voice-status strong { color: var(--ok); font-size: 13px; display: flex; align-items: center; gap: 4px; white-space: nowrap; }
  .voice-panel > .icon { padding: 5px; flex-shrink: 0; }
  .info { background: none; padding: 0; color: var(--text-3); display: inline-flex; }
  .info:hover, .info[aria-expanded='true'] { color: var(--text-1); }
  .ptt { font-size: 10px; font-weight: 700; padding: 0 5px; border-radius: 4px; background: var(--bg-3); color: var(--text-2); }
  .ptt.on { background: var(--ok); color: #06210f; }
  .ptt.muted-tag { background: var(--danger); color: #fff; }
  .voice-status strong.connecting { color: var(--warn); }
  .link { background: none; padding: 0; color: var(--text-2); font-size: 12px; text-align: left; }
  .link:hover { text-decoration: underline; }
  .user-panel {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 8px;
    background: var(--bg-0);
  }
  .user-panel .name { flex: 1; font-weight: 600; font-size: 14px; overflow: hidden; text-overflow: ellipsis; }
  .user-panel :global(.avatar) { margin-right: 4px; }
</style>
