<script>
  import Avatar from './Avatar.svelte';
  import { nameOf } from '../lib/directory.svelte.js';
  import Icon from './Icon.svelte';
  import { attachTrack } from '../lib/voice.svelte.js';

  let { channel, voice, members, sharers = [], onJoin, onVolumeMenu, onSoundboard } = $props();
  import { board } from '../lib/soundboard.svelte.js';

  // "Ada played 🎺 Air horn", for a few seconds.
  let now = $state(Date.now());
  $effect(() => {
    if (!board.recent) return;
    const t = setTimeout(() => (now = Date.now()), 3100);
    now = Date.now();
    return () => clearTimeout(t);
  });
  const recent = $derived(board.recent && now - board.recent.at < 3000 ? board.recent : null);

  const inHere = $derived(voice.channelId === channel.id);

  // voice.focused is an identity, so the sidebar's LIVE button can set it
  // before that person's stream has even arrived.
  const focusScreen = $derived(voice.screens.find((s) => s.identity === voice.focused) ?? null);
  const otherScreens = $derived(voice.screens.filter((s) => s !== focusScreen));
  // Show a placeholder while connecting or while their video is still arriving.
  const waitingFor = $derived.by(() => {
    if (focusScreen || !voice.focused) return null;
    const p = voice.participants.find((p) => p.identity === voice.focused);
    return voice.status === 'connecting' || p?.sharing ? voice.focused : null;
  });

  // Fullscreen the whole tile (not just the <video>) so the volume controls stay usable.
  function fullscreen(e) {
    e.stopPropagation();
    const tile = e.currentTarget.closest('.screen');
    if (document.fullscreenElement) document.exitFullscreen();
    else tile?.requestFullscreen();
  }

  // Hide the people tiles so a focused stream gets the whole area.
  // Remembered, so watching streams keeps the layout you chose.
  let hideTiles = $state(localStorage.getItem('hearth.hideStreamTiles') === '1');
  const hasStage = $derived(!!(focusScreen || waitingFor));
  const showTiles = $derived(!(hideTiles && hasStage));
  const tileCount = $derived(otherScreens.length + voice.participants.length);
  function toggleTiles() {
    hideTiles = !hideTiles;
    localStorage.setItem('hearth.hideStreamTiles', hideTiles ? '1' : '0');
  }


  function openMenu(e, id) {
    e.preventDefault();
    onVolumeMenu?.({ id, x: e.clientX, y: e.clientY });
  }
</script>

<section class="voice">
  {#if !inHere}
    <div class="idle">
      <h2><Icon name="speaker" size={22} /> {channel.name}</h2>
      {#if members.length}
        <p>{members.join(', ')} {members.length === 1 ? 'is' : 'are'} here.</p>
      {:else}
        <p>No one is here yet.</p>
      {/if}
      <div class="join-actions">
        <button class="primary" onclick={() => onJoin()}>Join voice</button>
        {#each sharers as id (id)}
          <button class="watch" onclick={() => onJoin(id)}>
            <span class="live">LIVE</span> Watch {nameOf(id)}
          </button>
        {/each}
      </div>
    </div>
  {:else}
    {#if focusScreen}
      <div class="stage">
        {@render screen(focusScreen, true)}
      </div>
    {:else if waitingFor}
      <div class="stage waiting">Joining {waitingFor}'s stream…</div>
    {/if}

    {#if hasStage}
      <button class="tiles-toggle" onclick={toggleTiles} aria-expanded={showTiles}
        title={showTiles ? 'Hide the people below the stream' : 'Show the people in this call'}>
        <span class="chev" class:up={!showTiles}><Icon name="chevron-down" size={14} /></span>
        {showTiles ? 'Hide' : 'Show'} participants{showTiles ? '' : ` (${tileCount})`}
      </button>
    {/if}
    {#if showTiles}
    <div class="grid" class:strip={focusScreen || waitingFor}>
      {#each otherScreens as s (s.key)}
        {@render screen(s, false)}
      {/each}
      {#each voice.participants as p (p.identity)}
        {@const hasScreen = voice.screens.some((s) => s.identity === p.identity)}
        {@const vol = voice.volumeOf(p.identity).voice}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="tile" class:speaking={voice.speaking.includes(p.identity)} class:clickable={hasScreen}
          onclick={() => hasScreen && (voice.focused = p.identity)}
          oncontextmenu={(e) => !p.local && openMenu(e, p.identity)}
          title={hasScreen ? `Watch ${nameOf(p.identity)}'s screen` : undefined}>
          {#if p.camera}
            <video class="cam" class:mirror={p.local} use:attachTrack={p.camera} autoplay playsinline muted></video>
          {:else}
            <Avatar id={p.identity} cls="big" />
          {/if}
          {#if p.sharing}<span class="live corner">LIVE</span>{/if}
          <span class="label">
            {nameOf(p.identity)}{p.local ? ' (you)' : ''}
            {#if p.micOff}<Icon name="mic-off" size={14} />{/if}
            {#if !p.local && vol !== 1}<span class="vol-tag">{Math.round(vol * 100)}%</span>{/if}
          </span>
          {#if !p.local}
            <button class="icon corner-btn" title="Volume for {nameOf(p.identity)}"
              onclick={(e) => { e.stopPropagation(); openMenu(e, p.identity); }}>
              <Icon name={vol === 0 ? 'volume-x' : 'speaker'} size={16} />
            </button>
          {/if}
        </div>
      {/each}
    </div>
    {/if}

    {#if recent}
      <div class="sound-note" role="status">{nameOf(recent.user)} played {recent.sound.emoji || '🔊'} {recent.sound.name}</div>
    {/if}
    <div class="controls">
      <button class="round" class:danger={voice.muted || voice.deafened} title={voice.muted ? 'Unmute' : 'Mute'}
        onclick={() => voice.toggleMute()}>
        <Icon name={voice.muted || voice.deafened ? 'mic-off' : 'mic'} size={22} />
      </button>
      <button class="round" class:danger={voice.deafened} title={voice.deafened ? 'Undeafen' : 'Deafen'}
        onclick={() => voice.toggleDeafen()}>
        <Icon name={voice.deafened ? 'headphones-off' : 'headphones'} size={22} />
      </button>
      <button class="round" class:active={voice.camera} title={voice.camera ? 'Turn off camera' : 'Turn on camera'}
        disabled={voice.status !== 'connected' || (!voice.camera && !voice.canStream)} onclick={() => voice.toggleCamera()}>
        <Icon name={voice.camera ? 'camera' : 'camera-off'} size={22} />
      </button>
      <button class="round" class:active={voice.sharing} title={voice.sharing ? 'Stop sharing' : 'Share screen'}
        disabled={voice.status !== 'connected'} onclick={() => voice.toggleScreenShare()}>
        <Icon name="screen" size={22} />
      </button>
      <button class="round" title="Soundboard" data-soundboard-toggle disabled={voice.status !== 'connected'}
        onclick={(e) => onSoundboard?.(e.currentTarget.getBoundingClientRect())}>
        <Icon name="soundboard" size={22} />
      </button>
      <button class="round hang" title="Disconnect" onclick={() => voice.leave()}>
        <Icon name="hangup" size={22} />
      </button>
    </div>
  {/if}

  {#if voice.error}
    <div class="error">
      {voice.error}
      <button class="icon" title="Dismiss" onclick={() => (voice.error = '')}><Icon name="x" size={14} /></button>
    </div>
  {/if}
</section>

{#snippet screen(s, isFocus)}
  {@const sv = voice.volumeOf(s.identity).stream}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="tile screen" onclick={() => (voice.focused = isFocus ? null : s.identity)}
    oncontextmenu={(e) => !s.local && openMenu(e, s.identity)}
    title={isFocus ? 'Click to unfocus' : 'Click to focus'}>
    <video use:attachTrack={s.track} autoplay playsinline muted></video>
    <span class="label">{nameOf(s.identity)}'s screen{s.local ? ' (you)' : ''}</span>
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div class="screen-controls" onclick={(e) => e.stopPropagation()}>
      {#if !s.local}
        <button class="icon" title={sv === 0 ? 'Unmute stream' : 'Mute stream'}
          onclick={() => voice.setVolume(s.identity, 'stream', sv === 0 ? 1 : 0)}>
          <Icon name={sv === 0 ? 'volume-x' : 'speaker'} size={16} />
        </button>
        <input class="stream-vol" type="range" min="0" max="200" value={Math.round(sv * 100)}
          style:--fill="{sv * 50}%" title="Stream volume: {Math.round(sv * 100)}%" aria-label="Stream volume"
          oninput={(e) => voice.setVolume(s.identity, 'stream', e.currentTarget.valueAsNumber / 100)} />
        <span class="pct">{Math.round(sv * 100)}%</span>
      {/if}
      <button class="icon" title="Pop out into its own window" onclick={(e) => { e.stopPropagation(); voice.popOut(s.identity); }}><Icon name="popout" size={16} /></button>
      <button class="icon" title="Fullscreen" onclick={fullscreen}><Icon name="expand" size={16} /></button>
    </div>
  </div>
{/snippet}

<style>
  .voice {
    position: relative;
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    min-width: 0; /* don't let the tile strip push the stage wider than the window */
    background: #0c0d12;
    padding: 16px;
    gap: 12px;
  }
  .idle { margin: auto; text-align: center; }
  .idle h2 { display: flex; align-items: center; justify-content: center; gap: 8px; }
  .idle p { color: var(--text-2); }
  .stage { flex: 1; min-height: 0; display: flex; }
  .stage .tile { flex: 1; aspect-ratio: auto; }
  .stage.waiting {
    align-items: center;
    justify-content: center;
    background: #000;
    border-radius: 12px;
    color: var(--text-2);
  }
  .join-actions { display: flex; flex-direction: column; align-items: center; gap: 8px; }
  .watch { display: flex; align-items: center; gap: 8px; background: var(--bg-3); }
  .watch:hover { background: var(--bg-4); }
  .sound-note {
    position: absolute;
    top: 14px;
    left: 50%;
    transform: translateX(-50%);
    z-index: 5;
    padding: 5px 12px;
    border-radius: 14px;
    background: rgb(0 0 0 / 0.7);
    color: var(--text-1);
    font-size: 13px;
    pointer-events: none;
  }
  .tiles-toggle {
    align-self: center;
    display: flex;
    align-items: center;
    gap: 6px;
    margin: -6px 0;
    padding: 3px 12px;
    border-radius: 12px;
    background: var(--bg-2);
    color: var(--text-2);
    font-size: 12px;
  }
  .tiles-toggle:hover { color: var(--text-1); background: var(--bg-3); }
  .chev { display: inline-flex; transition: transform 0.15s; }
  .chev.up { transform: rotate(180deg); }
  .grid {
    flex: 1;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
    grid-auto-rows: minmax(140px, auto);
    gap: 12px;
    align-content: center;
    overflow-y: auto;
  }
  .grid.strip {
    flex: 0 0 120px;
    grid-template-columns: none;
    grid-auto-flow: column;
    grid-auto-columns: 200px;
    grid-auto-rows: 1fr;
    overflow-x: auto;
  }
  .tile {
    position: relative;
    background: var(--bg-2);
    border-radius: 12px;
    display: grid;
    place-items: center;
    aspect-ratio: 16 / 9;
    overflow: hidden;
    outline: 3px solid transparent;
    transition: outline-color 0.1s;
  }
  .grid.strip .tile { aspect-ratio: auto; }
  .tile.speaking { outline-color: var(--ok); }
  .tile.clickable { cursor: pointer; }
  .live.corner { position: absolute; top: 8px; left: 8px; }
  .screen { cursor: pointer; background: #000; }
  video { width: 100%; height: 100%; object-fit: contain; background: #000; }
  .label {
    position: absolute;
    left: 8px;
    bottom: 8px;
    background: rgb(0 0 0 / 0.6);
    padding: 2px 8px;
    border-radius: 6px;
    font-size: 13px;
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .screen-controls {
    position: absolute;
    right: 8px;
    bottom: 8px;
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 6px;
    border-radius: 8px;
    background: rgb(0 0 0 / 0.65);
    opacity: 0;
    transition: opacity 0.15s;
    cursor: default;
  }
  .screen:hover .screen-controls, .screen-controls:focus-within { opacity: 1; }
  .screen-controls .icon { color: var(--text-0); padding: 4px; }
  video.cam { position: absolute; inset: 0; object-fit: cover; }
  video.mirror { transform: scaleX(-1); }
  .stream-vol { width: 100px; }
  .pct { font-size: 12px; min-width: 36px; text-align: right; color: var(--text-1); font-variant-numeric: tabular-nums; }
  .screen:fullscreen { border-radius: 0; aspect-ratio: auto; }
  .corner-btn {
    position: absolute;
    top: 6px;
    right: 6px;
    opacity: 0;
    background: rgb(0 0 0 / 0.5);
    color: var(--text-0);
  }
  .tile:hover .corner-btn { opacity: 1; }
  .vol-tag { font-size: 11px; color: var(--warn); margin-left: 2px; }
  .tile :global(.avatar.big) { width: 72px; height: 72px; font-size: 30px; }
  .grid.strip :global(.avatar.big) { width: 40px; height: 40px; font-size: 18px; }
  .controls { display: flex; justify-content: center; gap: 12px; }
  .round {
    width: 52px;
    height: 52px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    background: var(--bg-3);
    color: var(--text-0);
    padding: 0;
  }
  .round:hover:not(:disabled) { background: var(--bg-4); }
  .round.danger { color: var(--danger); }
  .round.active { background: var(--accent); }
  .round.hang { background: var(--danger); }
  .error {
    position: absolute;
    top: 12px;
    left: 50%;
    transform: translateX(-50%);
    background: #4a1d22;
    color: #ffd7da;
    padding: 8px 12px;
    border-radius: 8px;
    display: flex;
    gap: 8px;
    align-items: center;
    max-width: 80%;
  }
</style>
