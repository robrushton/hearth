<script>
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';

  let { me, roles, onRenamed, onLogout, onClose } = $props();
  let name = $state(untrack(() => me.name));
  let error = $state('');
  let busy = $state(false);
  let saved = $state(false);

  const myRoles = $derived(roles.filter((r) => me.roles.includes(r.id)));

  async function save(e) {
    e.preventDefault();
    error = '';
    saved = false;
    busy = true;
    try {
      const updated = await api.rename(name.trim());
      onRenamed(updated);
      saved = true;
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="backdrop" onclick={(e) => e.target === e.currentTarget && onClose()}>
  <div class="dialog" role="dialog" aria-modal="true" aria-label="My account" tabindex="-1">
    <button class="icon close" title="Close (Esc)" onclick={onClose}><Icon name="x" /></button>
    <div class="who">
      <span class="avatar big">{me.name[0]?.toUpperCase()}</span>
      <div>
        <h2>{me.name}</h2>
        <div class="username">Signs in as <strong>{me.username}</strong></div>
        <div class="roles">
          {#each myRoles as r (r.id)}
            <span class="chip"><span class="swatch" style:background={r.color || 'var(--text-3)'}></span>{r.name}</span>
          {:else}
            <span class="none">No roles</span>
          {/each}
        </div>
      </div>
    </div>
    <form onsubmit={save}>
      <label>
        Display name
        <input bind:value={name} maxlength="32" oninput={() => (saved = false)} />
      </label>
      <p class="hint">What everyone sees. Your messages, reactions, pins, roles and volume settings move to the new name. Your username (for signing in) doesn't change.</p>
      {#if error}<div class="error" role="alert">{error}</div>{/if}
      <div class="actions">
        <button type="button" class="logout" onclick={onLogout}><Icon name="logout" size={16} /> Log out</button>
        <span class="spacer"></span>
        {#if saved}<span class="ok">Saved</span>{/if}
        <button type="submit" disabled={busy || !name.trim() || name.trim() === me.name}>Change display name</button>
      </div>
    </form>
  </div>
</div>

<style>
  .backdrop { position: fixed; inset: 0; z-index: 30; background: rgb(0 0 0 / 0.6); display: grid; place-items: center; }
  .dialog { position: relative; width: min(440px, 92vw); background: var(--bg-2); border-radius: 12px; padding: 24px; box-shadow: 0 20px 60px rgb(0 0 0 / 0.5); }
  .close { position: absolute; top: 12px; right: 12px; }
  .who { display: flex; align-items: center; gap: 14px; margin-bottom: 20px; }
  .avatar.big { width: 56px; height: 56px; font-size: 22px; }
  h2 { margin: 0 0 2px; font-size: 20px; }
  .username { color: var(--text-2); font-size: 12px; margin-bottom: 6px; }
  .roles { display: flex; flex-wrap: wrap; gap: 6px; }
  .chip { display: inline-flex; align-items: center; gap: 6px; background: var(--bg-3); border-radius: 12px; padding: 2px 8px; font-size: 12px; }
  .swatch { width: 10px; height: 10px; border-radius: 50%; }
  .none { color: var(--text-3); font-size: 12px; }
  label { display: flex; flex-direction: column; gap: 6px; font-size: 12px; font-weight: 600; color: var(--text-2); }
  .hint { color: var(--text-3); font-size: 12px; margin: 6px 0 0; }
  .error { color: var(--danger); font-size: 13px; margin-top: 8px; }
  .actions { display: flex; align-items: center; gap: 10px; margin-top: 18px; }
  .spacer { flex: 1; }
  .ok { color: var(--ok, #3ba55d); font-size: 13px; }
  .logout { display: flex; align-items: center; gap: 6px; background: none; color: var(--danger); padding: 6px 4px; }
  .logout:hover { text-decoration: underline; }
</style>
