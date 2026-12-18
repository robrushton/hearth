<script>
  import Avatar from './Avatar.svelte';
  import Icon from './Icon.svelte';
  import VoiceStats from './VoiceStats.svelte';
  import { isUnread, showsUnread } from '../lib/unread.js';

  let {
    serverName, channels, selectedId, voiceMembers, voiceSharing, voice, username, connected, colorOf, canCreate, canSettings,
    notify = { muted: false, level: 'mentions' }, desktopApp = false, onNotify,
    canMove = false, serverMutedNames = [], onMove,
    onSelect, onWatch, onVolumeMenu, onCreate, onDelete, onSettings, onAccount, onVoiceSettings,
  } = $props();

  // Inside the call, LiveKit is the freshest source; elsewhere use the server's view.
  function isSharing(channelId, name) {
    if (voice.channelId === channelId) {
      const p = voice.participants.find((p) => p.identity === name);
      if (p) return p.sharing;
    }
    return (voiceSharing[channelId] ?? []).includes(name);
  }

  const text = $derived(channels.filter((c) => c.kind === 'text'));
  const voiceChannels = $derived(channels.filter((c) => c.kind === 'voice'));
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
  let dragging = $state(null); // { name, from }
  let dropTarget = $state(null);

  function micOff(channelId, name) {
    if (voice.channelId !== channelId) return false;
    return voice.participants.find((p) => p.identity === name)?.micOff ?? false;
  }
</script>

<aside class="sidebar">
  <header>
    <span class="brand" title={serverName}><span class="name">{serverName}</span></span>
    <span class="dot" class:on={connected} title={connected ? 'Connected' : 'Reconnecting…'}></span>
    <button class="icon settings" class:muted-server={notify.muted} title="Notifications" aria-expanded={notifyOpen}
      onclick={() => (notifyOpen = !notifyOpen)}><Icon name={notify.muted || notify.level === 'none' ? 'bell-off' : 'bell'} size={16} /></button>
    {#if canSettings}
      <button class="icon settings" title="Server settings" onclick={onSettings}><Icon name="settings" size={16} /></button>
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

  <nav>
    <div class="section">
      <span>Text channels</span>
      {#if canCreate}
        <button class="icon" title="Create text channel" onclick={() => onCreate('text')}><Icon name="plus" size={14} /></button>
      {/if}
    </div>
    {#each text as ch (ch.id)}
      {@const unread = showsUnread(ch, notify.muted) && ch.id !== selectedId}
      {@const mentions = isUnread(ch) && ch.id !== selectedId ? ch.mentions ?? 0 : 0}
      <div class="row" class:unread class:muted={ch.muted || notify.muted}>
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
    {/each}

    <div class="section">
      <span>Voice channels</span>
      {#if canCreate}
        <button class="icon" title="Create voice channel" onclick={() => onCreate('voice')}><Icon name="plus" size={14} /></button>
      {/if}
    </div>
    {#each voiceChannels as ch (ch.id)}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="row" class:drop={dropTarget === ch.id}
        ondragover={(e) => { if (dragging && dragging.from !== ch.id) { e.preventDefault(); dropTarget = ch.id; } }}
        ondragleave={() => dropTarget === ch.id && (dropTarget = null)}
        ondrop={(e) => { e.preventDefault(); if (dragging && dragging.from !== ch.id) onMove(dragging.name, ch.id); dragging = dropTarget = null; }}>
        <button class="channel" class:active={ch.id === selectedId} onclick={() => onSelect(ch)}>
          <Icon name="speaker" size={16} /> <span class="cname">{ch.name}</span>
          {#if ch.private}<span class="lock" title="Private channel"><Icon name="lock" size={12} /></span>{/if}
        </button>
        {#if canCreate}
          <button class="icon del" title="Delete {ch.name}" aria-label="Delete {ch.name}" onclick={() => onDelete(ch)}><Icon name="trash" size={14} /></button>
        {/if}
      </div>
      {#each voiceMembers[ch.id] ?? [] as name (name)}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="member" class:speaking={voice.channelId === ch.id && voice.speaking.includes(name)}
          oncontextmenu={(e) => { if (name !== username) { e.preventDefault(); onVolumeMenu({ name, x: e.clientX, y: e.clientY }); } }}
          draggable={canMove && name !== username}
          ondragstart={(e) => { dragging = { name, from: ch.id }; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', name); }}
          ondragend={() => (dragging = dropTarget = null)}
          title={name !== username ? (canMove ? 'Right-click for volume and moderation; drag to another voice channel' : 'Right-click for volume') : undefined}>
          <Avatar name={name} />
          <span class="name" style:color={colorOf(name) || null}>{name}</span>
          <span class="badges">
            {#if serverMutedNames.includes(name)}
              <span class="server-muted" title="Server muted"><Icon name="mic-off" size={13} /></span>
            {/if}
            {#if name !== username && voice.volumeOf(name).voice === 0}
              <span class="muted" title="You set {name} to 0%"><Icon name="volume-x" size={13} /></span>
            {/if}
            {#if isSharing(ch.id, name)}
              <button class="live live-btn" onclick={() => onWatch(ch, name)}
                title={voice.channelId === ch.id ? `Watch ${name}'s stream` : `Join ${ch.name} and watch ${name}'s stream`}>LIVE</button>
            {/if}
            {#if micOff(ch.id, name)}<span class="muted" title="Muted"><Icon name="mic-off" size={13} /></span>{/if}
          </span>
        </div>
      {/each}
    {/each}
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
          {#if serverMutedNames.includes(username)}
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
      <button class="icon" title="Disconnect" onclick={() => voice.leave()}><Icon name="hangup" /></button>
    </div>
  {/if}

  <div class="user-panel">
    <button class="me" title="Account: change name, log out" onclick={onAccount}>
      <Avatar name={username} />
      <span class="name" style:color={colorOf(username) || null}>{username}</span>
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
  .settings { margin-left: 6px; }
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
  .voice-status strong { color: var(--ok); font-size: 13px; display: flex; align-items: center; gap: 4px; }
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
