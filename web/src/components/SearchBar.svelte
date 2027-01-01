<script>
  import { isVideo } from '../lib/embeds.js';
  import { previewText } from '../lib/markdown.js';
  import { authorName } from '../lib/directory.svelte.js';
  import Avatar from './Avatar.svelte';
  import { api } from '../lib/api.js';
  import Icon from './Icon.svelte';

  // Header search box. Searches the open text channel or every text channel
  // you can see; "from:name" limits it to one person. Ctrl+F focuses it.
  let { channel, channels, colorOf, onJump } = $props();

  let q = $state('');
  let scope = $state('channel'); // 'channel' | 'all'
  let open = $state(false);
  let busy = $state(false);
  let error = $state('');
  let results = $state(null); // null until a search ran
  let input = $state();
  let el;
  let timer;
  let seq = 0;

  const inText = $derived(channel?.kind === 'text');
  const where = $derived(scope === 'all' || !inText ? 'all' : 'channel');
  const label = (c) => (c?.dm ? c.name : `#${c?.name ?? 'unknown'}`);
  const chanName = (id) => label(channels.find((c) => c.id === id));
  const terms = $derived(
    q.split(/\s+/).filter((w) => w && !/^from:/i.test(w)).map((w) => w.toLowerCase()),
  );

  async function run() {
    clearTimeout(timer);
    const query = q.trim();
    if (!query) {
      results = null;
      return;
    }
    const mine = ++seq;
    busy = true;
    error = '';
    try {
      const out = await api.search(query, where === 'channel' ? channel.id : null);
      if (mine === seq) results = out;
    } catch (e) {
      if (mine === seq) error = e.message;
    } finally {
      if (mine === seq) busy = false;
    }
  }

  function typed() {
    open = true;
    clearTimeout(timer);
    timer = setTimeout(run, 300);
  }

  function setScope(s) {
    scope = s;
    if (q.trim()) run();
  }

  function clear() {
    q = '';
    results = null;
    error = '';
    input?.focus();
  }

  // Split text into plain and highlighted parts for the search words.
  function parts(text) {
    if (!terms.length || !text) return [{ t: text }];
    const lower = text.toLowerCase();
    const out = [];
    let i = 0;
    while (i < text.length) {
      let best = -1, len = 0;
      for (const w of terms) {
        const j = lower.indexOf(w, i);
        if (j !== -1 && (best === -1 || j < best || (j === best && w.length > len))) {
          best = j;
          len = w.length;
        }
      }
      if (best === -1) break;
      if (best > i) out.push({ t: text.slice(i, best) });
      out.push({ t: text.slice(best, best + len), hit: true });
      i = best + len;
    }
    if (i < text.length) out.push({ t: text.slice(i) });
    return out;
  }

  function fmt(ms) {
    const d = new Date(ms);
    const sameDay = d.toDateString() === new Date().toDateString();
    return sameDay
      ? d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
      : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  }

  function jump(m) {
    open = false;
    onJump(m);
  }

  function keydown(e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
      e.preventDefault();
      input?.focus();
      input?.select();
      open = true;
    } else if (e.key === 'Escape' && open) {
      open = false;
      input?.blur();
    }
  }
</script>

<svelte:window
  onkeydown={keydown}
  onpointerdown={(e) => open && el && !el.contains(e.target) && (open = false)} />

<div class="search" bind:this={el}>
  <div class="box" class:focus={open}>
    <Icon name="search" size={15} />
    <input
      bind:this={input}
      bind:value={q}
      placeholder={where === 'channel' ? `Search ${label(channel)}` : 'Search all channels'}
      aria-label="Search messages"
      oninput={typed}
      onfocus={() => (open = true)}
      onkeydown={(e) => e.key === 'Enter' && run()} />
    {#if q}<button class="clear" title="Clear" onclick={clear}><Icon name="x" size={13} /></button>{/if}
  </div>

  {#if open && (q.trim() || results)}
    <div class="panel" role="dialog" aria-label="Search results">
      <div class="head">
        {#if inText}
          <div class="scope">
            <button class:on={where === 'channel'} onclick={() => setScope('channel')}>{label(channel)}</button>
            <button class:on={where === 'all'} onclick={() => setScope('all')}>All channels</button>
          </div>
        {/if}
        <span class="count">
          {#if busy}Searching…{:else if results}{results.length === 50 ? '50+ results' : `${results.length} result${results.length === 1 ? '' : 's'}`}{/if}
        </span>
      </div>
      {#if error}<p class="error">{error}</p>{/if}
      <div class="list">
        {#if results}
          {#each results as m (m.id)}
            <button class="hit" onclick={() => jump(m)}>
              <div class="top">
                <Avatar id={m.authorId} name={m.author} />
                <strong style:color={colorOf(m.authorId) || null}>{authorName(m)}</strong>
                {#if where === 'all'}<span class="chan">{chanName(m.channelId)}</span>{/if}
                <time>{fmt(m.createdAt)}</time>
              </div>
              <p>{#each parts(previewText(m.content)) as p}{#if p.hit}<mark>{p.t}</mark>{:else}{p.t}{/if}{/each}</p>
              {#if m.fileName}<span class="img"><Icon name="paperclip" size={12} /> <bdi>{m.fileName}</bdi></span>{:else if m.imageUrl}<span class="img"><Icon name="image" size={12} /> {isVideo(m.imageUrl) ? 'video' : 'image'}</span>{/if}
            </button>
          {:else}
            {#if !busy}<p class="empty">No messages found.</p>{/if}
          {/each}
        {/if}
      </div>
      <footer>Every word must appear. Add <code>from:name</code> to search one person's messages.</footer>
    </div>
  {/if}
</div>

<style>
  .search { position: relative; margin-left: auto; }
  .box {
    display: flex;
    align-items: center;
    gap: 6px;
    width: 220px;
    padding: 0 8px;
    height: 30px;
    border-radius: 6px;
    background: var(--bg-0, #111216);
    color: var(--text-3);
    transition: width 0.15s;
  }
  .box.focus { width: 300px; color: var(--text-2); outline: 1px solid var(--accent); }
  input { flex: 1; min-width: 0; background: none; border: none; outline: none; padding: 0; color: var(--text-0); font: inherit; font-size: 13px; }
  .clear { background: none; padding: 2px; color: var(--text-3); display: flex; border-radius: 4px; }
  .clear:hover { color: var(--text-0); }
  .panel {
    position: absolute;
    right: 0;
    top: calc(100% + 8px);
    z-index: 20;
    width: 440px;
    max-height: min(580px, 75vh);
    display: flex;
    flex-direction: column;
    background: var(--bg-1);
    border: 1px solid var(--bg-4);
    border-radius: 10px;
    box-shadow: 0 8px 30px rgb(0 0 0 / 0.5);
    overflow: hidden;
  }
  .head { display: flex; align-items: center; gap: 8px; padding: 10px 12px; border-bottom: 1px solid var(--bg-3); }
  .scope { display: flex; gap: 4px; }
  .scope button { font-size: 12px; padding: 4px 10px; border-radius: 12px; background: var(--bg-3); color: var(--text-2); }
  .scope button.on { background: var(--accent); color: white; }
  .count { margin-left: auto; font-size: 12px; color: var(--text-3); }
  .list { overflow-y: auto; padding: 6px; display: flex; flex-direction: column; gap: 4px; }
  .hit { display: block; width: 100%; text-align: left; background: none; color: inherit; padding: 8px 10px; border-radius: 8px; font: inherit; }
  .hit:hover { background: var(--bg-3); }
  .top { display: flex; align-items: center; gap: 8px; font-size: 13px; }
  .top :global(.avatar) { width: 22px; height: 22px; font-size: 10px; }
  .chan { color: var(--text-2); font-size: 12px; }
  .top time { margin-left: auto; color: var(--text-3); font-size: 12px; }
  p { margin: 4px 0 0 30px; font-size: 14px; line-height: 1.4; white-space: pre-wrap; word-wrap: break-word;
    display: -webkit-box; -webkit-line-clamp: 4; line-clamp: 4; -webkit-box-orient: vertical; overflow: hidden; }
  mark { background: rgb(250 176 5 / 0.3); color: var(--text-0); border-radius: 2px; padding: 0 1px; }
  .img { display: inline-flex; align-items: center; gap: 4px; margin: 4px 0 0 30px; font-size: 12px; color: var(--text-3); }
  .empty { margin: 0; padding: 24px; text-align: center; color: var(--text-2); font-size: 13px; }
  .error { margin: 8px 12px; color: var(--danger); font-size: 13px; }
  footer { padding: 8px 12px; font-size: 12px; color: var(--text-3); border-top: 1px solid var(--bg-3); }
  code { background: var(--bg-3); padding: 0 4px; border-radius: 3px; }
</style>
