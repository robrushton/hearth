<script>
  import { api } from '../lib/api.js';

  // Admins: there is a newer server version, and a button that installs it.
  let { update } = $props();
  let step = $state(''); // '' | 'asking' | 'installing' | 'restarting'
  let error = $state('');

  async function install() {
    step = 'installing';
    error = '';
    try {
      await api.installUpdate();
      step = 'restarting'; // the page reloads itself once the new version answers
    } catch (e) {
      error = e.message;
      step = '';
    }
  }
</script>

<div class="update" role="status">
  <strong>Update available: Hearth {update.version}</strong> (this server runs {update.current})
  {#if step === 'installing'}
    <p>Downloading Hearth {update.version} and making a backup…</p>
  {:else if step === 'restarting'}
    <p>Restarting. This page reloads when the server is back, usually within a few seconds.</p>
  {:else if update.install}
    <p>
      It makes a backup, then restarts: everyone is disconnected for a few seconds, and calls end. The current
      version is kept beside the new one. <a href={update.url} target="_blank" rel="noreferrer">See the release</a>
    </p>
    {#if step === 'asking'}
      <button class="go" onclick={install}>Update and restart now</button>
      <button onclick={() => (step = '')}>Cancel</button>
    {:else}
      <button class="go" onclick={() => (step = 'asking')}>Update…</button>
    {/if}
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if error || !update.install}
    <p>To do it by hand: on the server's computer, stop Hearth, copy its data folder somewhere safe, then replace
      <code>hearth-server.exe</code> with the new one from the <a href={update.url} target="_blank" rel="noreferrer">release page</a>.</p>
  {/if}
</div>

<style>
  .update { background: var(--bg-1); border: 1px solid var(--ok); border-radius: 10px; padding: 12px 14px; margin: 0 36px 18px 0; font-size: 14px; }
  p { margin: 6px 0 0; color: var(--text-2); font-size: 13px; line-height: 1.5; }
  a { color: var(--accent); }
  button { margin: 10px 6px 0 0; }
  .go { background: var(--ok); color: #06150c; }
  .error { color: var(--danger); }
</style>
