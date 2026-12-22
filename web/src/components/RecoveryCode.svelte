<script>
  // Shows a recovery code the one time it can be seen.
  let { code, username, serverName, onClose } = $props();
  let copied = $state(false);
  let copyFailed = $state(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
      copied = true;
    } catch {
      copyFailed = true; // the code can still be selected by hand
    }
  }

  function save() {
    const text = `${serverName || 'Hearth'} (${location.host})\nUsername: ${username}\nRecovery code: ${code}\n\nTo use it: on the sign-in screen, choose "Forgot your password?". It works once.\n`;
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
    Object.assign(document.createElement('a'), { href: url, download: 'hearth-recovery-code.txt' }).click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
</script>

<div class="backdrop">
  <div class="dialog" role="dialog" aria-modal="true" aria-label="Your recovery code">
    <h2>Your recovery code</h2>
    <p>If you forget your password, this gets you back in. Keep it somewhere safe: it isn't shown again.</p>
    <div class="recovery">{code}</div>
    {#if copyFailed}<p>Couldn't copy it. Select the code and copy it yourself.</p>{/if}
    <div class="actions">
      <button type="button" onclick={copy}>{copied ? 'Copied' : 'Copy'}</button>
      <button type="button" onclick={save}>Save as a file</button>
      <span class="spacer"></span>
      <button type="button" class="primary" onclick={onClose}>I've saved it</button>
    </div>
  </div>
</div>

<style>
  .backdrop { position: fixed; inset: 0; z-index: 40; background: rgb(0 0 0 / 0.6); display: grid; place-items: center; }
  .dialog { width: min(440px, 92vw); background: var(--bg-2); border-radius: 12px; padding: 24px; box-shadow: 0 20px 60px rgb(0 0 0 / 0.5); }
  h2 { margin: 0 0 8px; font-size: 20px; }
  p { margin: 0 0 14px; color: var(--text-2); font-size: 14px; line-height: 1.45; }
  .recovery { user-select: all; font: 600 17px/1.4 ui-monospace, Consolas, monospace; letter-spacing: 0.5px; text-align: center; background: var(--bg-1); border-radius: 8px; padding: 14px 8px; margin-bottom: 14px; overflow-wrap: anywhere; }
  .actions { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
  .spacer { flex: 1; }
  .primary { padding: 8px 14px; }
</style>
