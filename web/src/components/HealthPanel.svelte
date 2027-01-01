<script>
  import { api } from '../lib/api.js';

  // Server settings → Health (admins): how the server is doing, and backups.
  let h = $state(null);
  let error = $state('');
  let backingUp = $state(false);

  async function load() {
    try {
      h = await api.health();
      error = '';
    } catch (err) {
      error = err.message;
    }
  }

  $effect(() => {
    load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  });

  async function backupNow() {
    backingUp = true;
    try {
      await api.backupNow();
      await load();
    } catch (err) {
      error = err.message;
    } finally {
      backingUp = false;
    }
  }

  function bytes(n) {
    if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`;
    if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
    if (n >= 1 << 10) return `${Math.round(n / (1 << 10))} KB`;
    return `${n} B`;
  }
  function duration(ms) {
    const m = Math.floor(ms / 60000);
    const d = Math.floor(m / 1440), hr = Math.floor((m % 1440) / 60), min = m % 60;
    return d ? `${d} d ${hr} h` : hr ? `${hr} h ${min} min` : `${min} min`;
  }
  const when = (t) => new Date(t).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
  function until(t, now) {
    const ms = t - now;
    return ms <= 60000 ? 'in a minute' : `in ${duration(ms)}`;
  }
</script>

<h3>Health</h3>
{#if error}<div class="error" role="alert">{error}</div>{/if}
{#if h}
  <div class="cards">
    <div class="card">
      <span class="label">Server</span>
      <strong class="ok">Running</strong>
      <span>up {duration(h.now - h.startedAt)} · version {h.version}</span>
      <span class="dim">{h.os} · {h.goVersion} · {h.memoryMB.toFixed(0)} MB memory</span>
    </div>
    <div class="card">
      <span class="label">Voice (LiveKit, {h.livekitMode})</span>
      {#if h.livekitOk}
        <strong class="ok">Answering</strong>
        <span>{h.livekitMs} ms · {h.inVoice} in voice</span>
        {#each h.rooms.filter((r) => r.participants) as r (r.channel)}
          <span class="dim">{r.channel}: {r.participants}</span>
        {/each}
      {:else}
        <strong class="bad">Not answering</strong>
        <span class="dim" title={h.livekitError}>{h.livekitError}</span>
      {/if}
    </div>
    <div class="card">
      <span class="label">People</span>
      <strong>{h.online} online</strong>
      <span>{h.members} members · {h.connections} connection{h.connections === 1 ? '' : 's'}</span>
      <span class="dim">{h.channels} channels · {h.messages.toLocaleString()} messages</span>
    </div>
    <div class="card">
      <span class="label">Storage</span>
      <strong>{bytes(h.databaseBytes + h.uploadsBytes)}</strong>
      <span>database {bytes(h.databaseBytes)} · uploads {bytes(h.uploadsBytes)} ({h.uploadsFiles} files)</span>
      <span class="dim">{h.diskFreeBytes ? `${bytes(h.diskFreeBytes)} free on the drive · ` : ''}{h.retentionDays ? `messages kept ${h.retentionDays} days` : 'messages kept forever'}</span>
    </div>
  </div>

  <div class="backups-head">
    <h4>Backups</h4>
    <button onclick={backupNow} disabled={backingUp}>{backingUp ? 'Backing up…' : 'Back up now'}</button>
  </div>
  <p class="note">
    Each backup is a zip of the database and every upload, kept in <code>{h.dataDir}</code> under <code>backups</code>.
    {#if h.backupEveryHours}
      Made every {h.backupEveryHours} hours (next {until(h.nextBackup, h.now)}); the newest {h.backupKeep} are kept.
    {:else}
      Automatic backups are off (<code>backupEveryHours</code> in hearth.json).
    {/if}
    {#if h.backupCopyDir && !h.backupCopyError}
      Each is copied to <code>{h.backupCopyDir}</code> too.
    {:else if !h.backupCopyDir}
      They share a drive with the server: set <code>backupCopyDir</code> in hearth.json to keep copies somewhere else.
    {/if}
    To restore one, stop the server and run <code>hearth-server.exe --restore &lt;zip&gt;</code>; what was there is moved aside, not deleted.
  </p>
  {#if h.backupError}
    <div class="error" role="alert">Last backup failed. {h.backupError}</div>
  {/if}
  {#if h.backupCopyError}
    <div class="error" role="alert">Backups aren't being copied to {h.backupCopyDir}: {h.backupCopyError}</div>
  {/if}
  {#if h.backups.length}
    <div class="list">
      {#each h.backups as b (b.name)}
        <div class="backup">
          <span>{when(b.created)}</span>
          <span class="dim">{bytes(b.size)}</span>
          <a href="/api/admin/backups/{b.name}" download={b.name}>Download</a>
        </div>
      {/each}
    </div>
  {:else}
    <p class="note">No backups yet.</p>
  {/if}
{:else if !error}
  <p class="note">Loading…</p>
{/if}

<style>
  .cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 10px; margin-bottom: 20px; }
  .card { background: var(--bg-1); border: 1px solid var(--bg-4); border-radius: 10px; padding: 12px; display: flex; flex-direction: column; gap: 3px; font-size: 13px; min-width: 0; }
  .card span { overflow: hidden; text-overflow: ellipsis; }
  .label { font-size: 11px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.03em; color: var(--text-3); }
  .card strong { font-size: 16px; color: var(--text-0); }
  .ok { color: var(--ok) !important; }
  .bad { color: var(--danger) !important; }
  .dim { color: var(--text-3); font-size: 12px; }
  .backups-head { display: flex; align-items: center; justify-content: space-between; }
  h4 { margin: 0; font-size: 15px; }
  .note { color: var(--text-2); font-size: 13px; line-height: 1.5; }
  code { background: var(--bg-1); padding: 1px 4px; border-radius: 4px; font-size: 12px; word-break: break-all; }
  .list { display: flex; flex-direction: column; border: 1px solid var(--bg-4); border-radius: 8px; overflow: hidden; }
  .backup { display: grid; grid-template-columns: 1fr auto auto; gap: 16px; align-items: center; padding: 8px 12px; font-size: 13px; }
  .backup + .backup { border-top: 1px solid var(--bg-4); }
  .backup a { color: var(--accent); }
  .error { color: var(--danger); margin-bottom: 10px; }
</style>
