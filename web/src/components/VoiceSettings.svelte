<script>
  import Icon from './Icon.svelte';
  import { binds, globalState, capture, comboFromEvent, save, applyPushToTalk } from '../lib/keybinds.svelte.js';

  let { onClose } = $props();

  const desktop = !!window.hearthDesktop?.setShortcuts;
  let recording = $state(null); // 'mute' | 'deafen' | 'ptt' while waiting for a key

  const ACTIONS = [
    { id: 'mute', label: 'Toggle mute' },
    { id: 'deafen', label: 'Toggle deafen' },
  ];

  function record(action) {
    recording = action;
    capture.active = true;
  }

  function stop() {
    recording = null;
    capture.active = false;
  }

  function onKey(e) {
    if (!recording) {
      if (e.key === 'Escape') onClose();
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    if (e.type === 'keydown' && e.key === 'Escape') return stop();
    const combo = comboFromEvent(e);
    if (!combo) return; // a modifier on its own: wait for the rest
    binds[recording] = combo;
    if (recording === 'ptt') {
      binds.pushToTalk = true;
      applyPushToTalk();
    }
    save();
    stop();
  }

  function clear(action) {
    binds[action] = '';
    if (action === 'ptt') {
      binds.pushToTalk = false;
      applyPushToTalk();
    }
    save();
  }

  function togglePtt(e) {
    binds.pushToTalk = e.currentTarget.checked;
    applyPushToTalk();
    save();
  }

  function close() {
    stop();
    onClose();
  }
</script>

<svelte:window onkeydown={onKey} onmousedown={(e) => recording && (e.button === 3 || e.button === 4) && onKey(e)} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="backdrop" onclick={(e) => e.target === e.currentTarget && close()}>
  <div class="dialog" role="dialog" aria-modal="true" aria-label="Voice settings" tabindex="-1">
    <button class="icon close" title="Close (Esc)" onclick={close}><Icon name="x" /></button>
    <h2>Voice settings</h2>

    <h3>Push to talk</h3>
    <label class="switch-row">
      <span>
        <strong>Use push to talk</strong>
        <small>Your mic only sends while you hold the key.</small>
      </span>
      <input type="checkbox" class="switch" checked={binds.pushToTalk} disabled={!binds.ptt} onchange={togglePtt} />
    </label>
    {@render bind('ptt', 'Push-to-talk key')}

    <h3>Keybinds</h3>
    {#each ACTIONS as a (a.id)}
      {@render bind(a.id, a.label)}
    {/each}

    <p class="note">
      {#if desktop}
        Mute and deafen keys work even while another app, like a game, has focus. Push to talk works only while the Hearth window is focused.
      {:else}
        In the browser, keybinds work only while this tab has focus. The desktop app makes mute and deafen work everywhere.
      {/if}
      Side mouse buttons (Mouse4 / Mouse5) work for push to talk.
    </p>
    {#if globalState.failed.length}
      <p class="error">Another app already uses the {globalState.failed.join(' and ')} key, so it only works while Hearth is focused. Pick a different key to make it global.</p>
    {/if}
  </div>
</div>

{#snippet bind(action, label)}
  <div class="bind">
    <span>{label}</span>
    <button class="key" class:recording={recording === action} onclick={() => (recording === action ? stop() : record(action))}>
      {#if recording === action}Press a key… (Esc to cancel){:else if binds[action]}<kbd>{binds[action]}</kbd>{:else}Not set{/if}
    </button>
    {#if binds[action]}
      <button class="icon" title="Clear" onclick={() => clear(action)}><Icon name="x" size={14} /></button>
    {/if}
  </div>
{/snippet}

<style>
  .backdrop { position: fixed; inset: 0; z-index: 30; background: rgb(0 0 0 / 0.6); display: grid; place-items: center; }
  .dialog { position: relative; width: min(480px, 92vw); background: var(--bg-2); border-radius: 12px; padding: 24px; box-shadow: 0 20px 60px rgb(0 0 0 / 0.5); }
  .close { position: absolute; top: 12px; right: 12px; }
  h2 { margin: 0 0 8px; font-size: 20px; }
  h3 { margin: 18px 0 8px; font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-2); }
  .switch-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; margin-bottom: 8px; }
  .switch-row span { display: flex; flex-direction: column; gap: 2px; }
  .switch-row strong { font-size: 14px; font-weight: 500; }
  .switch-row small { color: var(--text-2); font-size: 12px; }
  .switch { appearance: none; width: 36px; height: 20px; border-radius: 10px; background: var(--bg-4); position: relative; cursor: pointer; flex: none; padding: 0; border: none; }
  .switch::after { content: ''; position: absolute; top: 2px; left: 2px; width: 16px; height: 16px; border-radius: 50%; background: white; transition: left 0.15s; }
  .switch:checked { background: var(--accent); }
  .switch:checked::after { left: 18px; }
  .switch:disabled { opacity: 0.5; cursor: not-allowed; }
  .bind { display: flex; align-items: center; gap: 10px; padding: 6px 0; }
  .bind > span { flex: 1; font-size: 14px; color: var(--text-1); }
  .key { min-width: 150px; background: var(--bg-0); color: var(--text-1); font-size: 13px; }
  .key.recording { outline: 2px solid var(--accent); color: var(--text-0); }
  kbd { font-family: inherit; font-weight: 600; }
  .note { color: var(--text-2); font-size: 12px; line-height: 1.5; margin: 16px 0 0; }
  .error { color: var(--warn); font-size: 12px; margin: 8px 0 0; }
</style>
