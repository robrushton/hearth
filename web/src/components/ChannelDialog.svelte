<script>
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';

  // Create a channel (mode "create", kind preset from the + button) or delete
  // one (mode "delete", channel given). The server tells every client about
  // the change; onDone gets the new channel after a create.
  let { mode, kind: initialKind = 'text', categoryId = 0, channel = null, onDone, onClose } = $props();

  let kind = $state(untrack(() => initialKind));
  let name = $state('');
  let error = $state('');
  let busy = $state(false);

  // Text channel names are lower-case with dashes, as the server stores them.
  const preview = $derived(kind === 'text' ? name.trim().toLowerCase().replace(/\s+/g, '-') : name.trim());

  async function submit(e) {
    e.preventDefault();
    error = '';
    busy = true;
    try {
      if (mode === 'create') onDone(await api.createChannel(name.trim(), kind, categoryId));
      else {
        await api.deleteChannel(channel.id);
        onDone(null);
      }
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  function focus(el) {
    el.focus();
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="backdrop" onclick={(e) => e.target === e.currentTarget && onClose()}>
  <div class="dialog" role="dialog" aria-modal="true" aria-label={mode === 'create' ? 'Create channel' : 'Delete channel'}>
  <form onsubmit={submit}>
    <button type="button" class="icon close" title="Close (Esc)" onclick={onClose}><Icon name="x" /></button>

    {#if mode === 'create'}
      <h2>Create channel</h2>
      <div class="kinds" role="radiogroup" aria-label="Channel type">
        <button type="button" role="radio" aria-checked={kind === 'text'} class:active={kind === 'text'} onclick={() => (kind = 'text')}>
          <Icon name="hash" size={18} />
          <span><strong>Text</strong><small>Messages, images and replies</small></span>
        </button>
        <button type="button" role="radio" aria-checked={kind === 'voice'} class:active={kind === 'voice'} onclick={() => (kind = 'voice')}>
          <Icon name="speaker" size={18} />
          <span><strong>Voice</strong><small>Drop in to talk and share your screen</small></span>
        </button>
      </div>
      <label>Channel name
        <span class="field">
          <Icon name={kind === 'text' ? 'hash' : 'speaker'} size={16} />
          <input bind:value={name} maxlength="50" placeholder={kind === 'text' ? 'new-channel' : 'New Channel'} use:focus />
        </span>
      </label>
      {#if kind === 'text' && preview && preview !== name.trim()}
        <p class="hint">Will be created as #{preview}</p>
      {/if}
    {:else}
      <h2>Delete {channel.kind === 'text' ? '#' : ''}{channel.name}?</h2>
      <p class="warn">
        {#if channel.kind === 'text'}
          Every message, image and pin in this channel will be deleted for everyone. This can't be undone.
        {:else}
          Anyone in this voice channel will be disconnected. This can't be undone.
        {/if}
      </p>
    {/if}

    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <span class="spacer"></span>
      <button type="button" class="secondary" onclick={onClose}>Cancel</button>
      {#if mode === 'create'}
        <button type="submit" disabled={busy || !name.trim()}>Create channel</button>
      {:else}
        <button type="submit" class="destructive" disabled={busy}>Delete channel</button>
      {/if}
    </div>
  </form>
  </div>
</div>

<style>
  .backdrop { position: fixed; inset: 0; z-index: 30; background: rgb(0 0 0 / 0.6); display: grid; place-items: center; }
  .dialog { position: relative; width: min(440px, 92vw); background: var(--bg-2); border-radius: 12px; padding: 24px; box-shadow: 0 20px 60px rgb(0 0 0 / 0.5); }
  .close { position: absolute; top: 12px; right: 12px; }
  h2 { margin: 0 0 16px; font-size: 20px; padding-right: 30px; overflow-wrap: anywhere; }
  .kinds { display: flex; flex-direction: column; gap: 8px; margin-bottom: 16px; }
  .kinds button { display: flex; align-items: center; gap: 12px; text-align: left; background: var(--bg-3); color: var(--text-2); padding: 10px 12px; border-radius: 8px; border: 1px solid transparent; }
  .kinds button:hover { background: var(--bg-4); }
  .kinds button.active { border-color: var(--accent); color: var(--text-0); background: var(--bg-4); }
  .kinds span { display: flex; flex-direction: column; gap: 2px; }
  .kinds strong { font-size: 14px; color: var(--text-0); font-weight: 600; }
  .kinds small { font-size: 12px; color: var(--text-2); }
  label { display: flex; flex-direction: column; gap: 6px; font-size: 12px; font-weight: 600; color: var(--text-2); }
  .field { display: flex; align-items: center; gap: 6px; background: var(--bg-0); border-radius: 6px; padding-left: 10px; color: var(--text-3); }
  .field input { flex: 1; background: none; border: none; padding-left: 0; }
  .hint { color: var(--text-3); font-size: 12px; margin: 6px 0 0; }
  .warn { color: var(--text-1); font-size: 14px; line-height: 1.45; margin: 0; }
  .error { color: var(--danger); font-size: 13px; margin: 10px 0 0; }
  .actions { display: flex; align-items: center; gap: 10px; margin-top: 20px; }
  .spacer { flex: 1; }
  .secondary { background: var(--bg-4); color: var(--text-1); }
  .destructive { background: var(--danger); color: #fff; }
</style>
