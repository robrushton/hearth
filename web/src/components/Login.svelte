<script>
  import { api } from '../lib/api.js';
  import Logo from './Logo.svelte';

  // Set by the desktop app (see desktop/app-preload.js); absent in a browser.
  const desktop = window.hearthDesktop;

  let { onLogin } = $props();
  // login, or the two sign-up steps: code (checked first), then account
  let mode = $state('login');
  let username = $state('');
  let displayName = $state('');
  let password = $state('');
  let confirm = $state('');
  let code = $state('');
  let error = $state('');
  let busy = $state(false);
  let setupNeeded = $state(false); // no accounts yet: sign up with the server's setup code

  // Opened from an invite link (hearth://join?...&code=...): start sign-up with the code filled in.
  const invite = new URLSearchParams(location.search).get('invite');
  if (invite) {
    code = invite.slice(0, 20);
    mode = 'code';
    history.replaceState(null, '', location.pathname);
  }

  api.config().then((c) => {
    setupNeeded = !!c.setupNeeded;
    if (setupNeeded) mode = 'code';
    if (c.serverName) window.hearthDesktop?.setInfo?.({ name: c.serverName });
  }).catch(() => {});

  async function attempt(fn) {
    error = '';
    busy = true;
    try {
      await fn();
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  function submit(e) {
    e.preventDefault();
    if (mode === 'login') {
      attempt(async () => onLogin(await api.login(username.trim(), password)));
    } else if (mode === 'reset') {
      if (password !== confirm) {
        error = "The passwords don't match.";
        return;
      }
      attempt(async () => onLogin(await api.resetPassword(code, password)));
    } else if (mode === 'code') {
      attempt(async () => {
        await api.checkInvite(code);
        mode = 'account';
        password = confirm = '';
      });
    } else {
      if (password !== confirm) {
        error = "The passwords don't match.";
        return;
      }
      attempt(async () => onLogin(await api.register(username.trim(), password, code, displayName.trim())));
    }
  }

  function go(next) {
    mode = next;
    error = '';
    password = confirm = '';
    if (next === 'code' || next === 'reset') code = '';
  }
</script>

<div class="login">
  <form onsubmit={submit}>
    <div class="brand"><Logo size={44} /><h1>Hearth</h1></div>

    {#if mode === 'login'}
      <label>
        Username
        <!-- svelte-ignore a11y_autofocus -->
        <input bind:value={username} maxlength="32" autocomplete="username" autofocus required />
      </label>
      <label>
        Password
        <input type="password" bind:value={password} autocomplete="current-password" required />
      </label>
    {:else if mode === 'reset'}
      <p>Forgot your password? Enter your recovery code, or ask an admin for a reset code (Server settings → Members), and choose a new password.</p>
      <label>
        Recovery or reset code
        <!-- svelte-ignore a11y_autofocus -->
        <input class="code" class:long={code.length > 12} bind:value={code} maxlength="30" placeholder="XXXX-XXXX" autocomplete="off" spellcheck="false" autofocus required />
      </label>
      <label>
        New password
        <input type="password" bind:value={password} minlength="8" autocomplete="new-password" required />
      </label>
      <label>
        Confirm password
        <input type="password" bind:value={confirm} autocomplete="new-password" required />
      </label>
    {:else if mode === 'code'}
      <p>
        {#if setupNeeded}
          This server has no accounts yet. Enter the setup code shown in the server's console; the account you create
          becomes the admin.
        {:else}
          Hearth is invite-only. Enter the code an admin gave you.
        {/if}
      </p>
      <label>
        {setupNeeded ? 'Setup code' : 'Invite code'}
        <!-- svelte-ignore a11y_autofocus -->
        <input class="code" bind:value={code} maxlength="12" placeholder="XXXX-XXXX" autocomplete="off"
          spellcheck="false" autofocus required />
      </label>
    {:else}
      <p class="ok">Code accepted. Set up your account.</p>
      <label>
        Username
        <!-- svelte-ignore a11y_autofocus -->
        <input bind:value={username} maxlength="32" autocomplete="username" autofocus required
          pattern={'[A-Za-z0-9_.\\-]{2,32}'} title="2–32 letters, numbers, dots, dashes or underscores; no spaces" />
        <small>For signing in. It can't be changed later.</small>
      </label>
      <label>
        Display name
        <input bind:value={displayName} maxlength="32" placeholder={username.trim() || 'Same as username'} />
        <small>What everyone sees. You can change it any time.</small>
      </label>
      <label>
        Password
        <input type="password" bind:value={password} minlength="8" autocomplete="new-password" required />
      </label>
      <label>
        Confirm password
        <input type="password" bind:value={confirm} autocomplete="new-password" required />
      </label>
    {/if}

    {#if error}<div class="error" role="alert">{error}</div>{/if}

    {#if mode === 'login'}
      <button type="submit" disabled={busy || !username.trim() || !password}>{busy ? '…' : 'Sign in'}</button>
    {:else if mode === 'reset'}
      <button type="submit" disabled={busy || !code.trim() || password.length < 8}>{busy ? '…' : 'Set password and sign in'}</button>
    {:else if mode === 'code'}
      <button type="submit" disabled={busy || !code.trim()}>{busy ? '…' : 'Continue'}</button>
    {:else}
      <button type="submit" disabled={busy || !username.trim() || !password}>{busy ? '…' : 'Create account'}</button>
    {/if}

    <div class="switch">
      {#if mode === 'login'}
        Have an invite code? <button type="button" class="link" onclick={() => go('code')}>Create an account</button>
        <br /><button type="button" class="link" onclick={() => go('reset')}>Forgot your password?</button>
      {:else if mode === 'reset'}
        <button type="button" class="link" onclick={() => go('login')}>Back to sign in</button>
      {:else if mode === 'account'}
        <button type="button" class="link" onclick={() => go('code')}>Use a different code</button>
      {:else if !setupNeeded}
        Already have an account? <button type="button" class="link" onclick={() => go('login')}>Sign in</button>
      {/if}
    </div>
    {#if desktop}
      <div class="switch server">
        <span title={location.host}>Server: {location.host}</span> ·
        <button type="button" class="link" onclick={() => desktop.changeServer()}>Change</button>
      </div>
    {/if}
  </form>
</div>

<style>
  .login {
    height: 100vh;
    display: grid;
    place-items: center;
    background: radial-gradient(circle at 30% 20%, #2b2f6b, var(--bg-0) 60%);
  }
  form {
    background: var(--bg-2);
    padding: 32px;
    border-radius: 12px;
    width: 360px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    box-shadow: 0 10px 40px rgb(0 0 0 / 0.4);
  }
  .brand { display: flex; flex-direction: column; align-items: center; gap: 6px; margin-bottom: 4px; }
  h1 { margin: 0; font-size: 28px; text-align: center; }
  p { margin: 0; color: var(--text-2); font-size: 14px; line-height: 1.4; }
  p.ok { color: var(--ok, #3ba55d); }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 12px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--text-2);
  }
  label input { text-transform: none; letter-spacing: normal; font-weight: normal; }
  label small { text-transform: none; letter-spacing: normal; font-weight: normal; color: var(--text-3); font-size: 12px; }
  input.code { text-transform: uppercase; letter-spacing: 0.15em; font-family: ui-monospace, monospace; font-size: 16px; }
  input.code.long { letter-spacing: 0; font-size: 14px; }
  button[type='submit'] { padding: 10px; }
  .error { color: var(--danger); font-size: 13px; }
  .switch { font-size: 13px; color: var(--text-2); text-align: center; min-height: 1em; }
  .link { background: none; padding: 0; color: var(--accent); }
  .server { color: var(--text-3); font-size: 12px; margin-top: -6px; }
  .link:hover { text-decoration: underline; }
</style>
