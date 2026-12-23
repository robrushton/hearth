<script>
  import HealthPanel from './HealthPanel.svelte';
  import Avatar from './Avatar.svelte';
  import { nameOf } from '../lib/directory.svelte.js';
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { P, PERM_INFO } from '../lib/perms.js';

  // Server settings: roles and their permissions, who has which role, and
  // which roles can see each channel. Every change is saved straight away;
  // the server then tells all clients to refresh, which updates these props.
  let { me, roles, users, channels, serverName, afk = { channelId: 0, minutes: 10 }, onClose } = $props();

  const canRoles = $derived((me.perms & P.MANAGE_ROLES) !== 0);
  const canChannels = $derived((me.perms & P.MANAGE_CHANNELS) !== 0);
  const canInvites = $derived((me.perms & P.CREATE_INVITES) !== 0);
  const isAdmin = $derived((me.perms & P.ADMIN) !== 0);
  let tab = $state(untrack(() => (isAdmin ? 'overview' : canRoles ? 'roles' : canChannels ? 'channels' : 'invites')));
  let newName = $state(untrack(() => serverName));
  let nameSaved = $state(false);

  function saveName(e) {
    e.preventDefault();
    nameSaved = false;
    run(async () => {
      const r = await api.renameServer(newName);
      newName = r.name;
      nameSaved = true;
    });
  }
  let error = $state('');
  let busy = $state(false);

  // Mirrors the server's rule: admins manage anything; others only roles
  // that grant nothing they lack, and never Administrator.
  function mayManage(perms) {
    if (isAdmin) return true;
    if (!canRoles || perms & P.ADMIN) return false;
    return (perms & ~me.perms) === 0;
  }

  async function run(fn) {
    error = '';
    busy = true;
    try {
      return await fn();
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  // ---- roles ----
  let selectedRole = $state(null);
  let draft = $state(null);
  const role = $derived(roles.find((r) => r.id === selectedRole));
  const dirty = $derived(
    !!(role && draft) && (draft.name !== role.name || draft.color !== role.color || draft.perms !== role.perms),
  );
  const memberCount = (id) => users.filter((u) => u.roles.includes(id)).length;

  function pickRole(r) {
    selectedRole = r.id;
    draft = { name: r.name, color: r.color, perms: r.perms };
    error = '';
  }
  // Start on the top role. Only when nothing is selected: a role we just
  // created isn't in `roles` until the server's refresh arrives.
  $effect(() => {
    if (tab === 'roles' && selectedRole === null && roles.length) untrack(() => pickRole(roles[0]));
  });

  function togglePerm(bit) {
    draft.perms ^= bit;
  }

  async function newRole() {
    const r = await run(() => api.createRole({ name: 'new role', color: '', perms: 0 }));
    if (r) pickRole(r);
  }

  async function saveRole() {
    const changes = { color: draft.color, perms: draft.perms };
    if (role.id !== 1) changes.name = draft.name;
    await run(() => api.updateRole(role.id, changes));
  }

  async function removeRole() {
    if (!confirm(`Delete the role "${role.name}"? ${memberCount(role.id)} member(s) will lose it, and channels limited to it will only be visible to the other roles allowed there (or just admins).`)) return;
    if (await run(() => api.deleteRole(role.id))) selectedRole = null;
  }

  // ---- members ----
  let memberQuery = $state('');
  const shownUsers = $derived(users.filter((u) => nameOf(u.id).toLowerCase().includes(memberQuery.trim().toLowerCase())));
  const assignable = $derived(roles.filter((r) => r.id !== 1));

  // ---- invites ----
  let invites = $state([]);
  let newExpiry = $state(24 * 7); // hours; 0 = never
  let newUses = $state(1); // 0 = unlimited
  let justMade = $state(null); // code just created, shown big
  let resetFor = $state(null); // { user, code } password reset code just made
  let kickArmed = $state(null); // member whose Kick button was clicked once
  let copied = $state('');

  async function loadInvites() {
    const list = await run(() => api.invites());
    if (list) invites = list;
    api.config().then((c) => {
      linkFingerprint = c.certFingerprint || '';
      if (!linkAddress) linkAddress = c.publicAddress || location.host;
    }).catch(() => {});
  }

  // Invite links (hearth://join?...) open the desktop app, add this server and
  // fill in the code. They carry the certificate fingerprint, so the friend
  // doesn't have to compare it by hand.
  let linkAddress = $state(localStorage.getItem('hearth.inviteAddress') || '');
  let linkFingerprint = $state('');
  const localAddress = $derived(/^(localhost|127\.|\[?::1|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/i.test(linkAddress.trim()));
  function inviteLink(code) {
    const p = new URLSearchParams({ server: linkAddress.trim(), code });
    if (linkFingerprint) p.set('fp', linkFingerprint);
    return `hearth://join?${p}`;
  }
  function saveLinkAddress() {
    localStorage.setItem('hearth.inviteAddress', linkAddress.trim());
  }
  $effect(() => {
    if (tab === 'invites') untrack(loadInvites);
  });

  async function makeInvite() {
    const inv = await run(() => api.createInvite(newExpiry, newUses));
    if (inv) {
      justMade = inv.code;
      loadInvites();
    }
  }

  async function revoke(inv) {
    if (!confirm(`Revoke invite ${inv.code}? Nobody will be able to sign up with it.`)) return;
    if (await run(() => api.revokeInvite(inv.code))) {
      if (justMade === inv.code) justMade = null;
      loadInvites();
    }
  }

  async function copy(code) {
    try {
      await navigator.clipboard.writeText(code);
      copied = code;
      setTimeout(() => copied === code && (copied = ''), 1500);
    } catch {
      error = "Couldn't copy; select the code and copy it yourself.";
    }
  }

  function fmtWhen(ms) {
    if (!ms) return 'never expires';
    const h = Math.round((ms - Date.now()) / 3_600_000);
    if (h < 1) return 'expires in under an hour';
    if (h < 48) return `expires in ${h} hour${h === 1 ? '' : 's'}`;
    return `expires in ${Math.round(h / 24)} days`;
  }

  // ---- channels ----
  let chanDrafts = $state({}); // channel id -> { private, roles }
  function chanDraft(ch) {
    return chanDrafts[ch.id] ?? { private: !!ch.private, roles: ch.roles ?? [] };
  }
  function editChan(ch, change) {
    chanDrafts[ch.id] = { ...chanDraft(ch), ...change };
  }
  function chanDirty(ch) {
    const d = chanDrafts[ch.id];
    if (!d) return false;
    return d.private !== !!ch.private || [...d.roles].sort().join() !== [...(ch.roles ?? [])].sort().join();
  }
  async function saveChan(ch) {
    const d = chanDraft(ch);
    if (d.private && !isAdmin && !d.roles.some((id) => me.roles.includes(id)) &&
      !confirm("You don't have any of the chosen roles, so you'll lose access to this channel. Continue?")) return;
    if (await run(() => api.setChannelAccess(ch.id, d.private, d.private ? d.roles : []))) delete chanDrafts[ch.id];
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="backdrop" onclick={(e) => e.target === e.currentTarget && onClose()}>
  <div class="dialog" role="dialog" aria-modal="true" aria-label="Server settings" tabindex="-1">
    <nav>
      <h2>Server settings</h2>
      {#if isAdmin}
        <button class:active={tab === 'overview'} onclick={() => (tab = 'overview')}>Overview</button>
      {/if}
      {#if canRoles}
        <button class:active={tab === 'roles'} onclick={() => (tab = 'roles')}>Roles</button>
        <button class:active={tab === 'members'} onclick={() => (tab = 'members')}>Members</button>
      {/if}
      {#if canChannels}
        <button class:active={tab === 'channels'} onclick={() => (tab = 'channels')}>Channels</button>
      {/if}
      {#if canInvites}
        <button class:active={tab === 'invites'} onclick={() => (tab = 'invites')}>Invites</button>
      {/if}
      {#if isAdmin}
        <button class:active={tab === 'health'} onclick={() => (tab = 'health')}>Health</button>
      {/if}
    </nav>

    <section>
      <button class="icon close" title="Close (Esc)" onclick={onClose}><Icon name="x" /></button>
      {#if error}<div class="error" role="alert">{error}</div>{/if}

      {#if me.serverUpdate && (tab === 'overview' || tab === 'health')}
        <div class="update" role="status">
          <strong>Update available: Hearth {me.serverUpdate.version}</strong> (this server runs {me.serverUpdate.current})
          <p>On the server's computer, stop Hearth, copy its data folder somewhere safe, then replace <code>hearth-server.exe</code>
            with the new one from the <a href={me.serverUpdate.url} target="_blank" rel="noreferrer">release page</a>.</p>
        </div>
      {/if}
      {#if tab === 'overview'}
        <h3>Overview</h3>
        <form class="rename" onsubmit={saveName}>
          <label class="grow">Server name
            <input bind:value={newName} maxlength="40" oninput={() => (nameSaved = false)} />
          </label>
          <button type="submit" disabled={busy || !newName.trim() || newName.trim() === serverName}>Save</button>
        </form>
        <p class="note">{nameSaved ? 'Saved. Everyone sees the new name now.' : 'Shown at the top of everyone\'s sidebar.'}</p>

        <h3>AFK channel</h3>
        <div class="afk">
          <label class="grow">Channel
            <select value={afk.channelId} disabled={busy}
              onchange={(e) => run(() => api.setAFK(Number(e.currentTarget.value), afk.minutes))}>
              <option value={0}>No AFK channel</option>
              {#each channels.filter((c) => c.kind === 'voice') as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
            </select>
          </label>
          <label>Move after
            <select value={afk.minutes} disabled={busy || !afk.channelId}
              onchange={(e) => run(() => api.setAFK(afk.channelId, Number(e.currentTarget.value)))}>
              {#each [1, 5, 10, 15, 30, 60] as m (m)}<option value={m}>{m} minute{m === 1 ? '' : 's'}</option>{/each}
            </select>
          </label>
        </div>
        <p class="note">People in voice who haven't talked for that long are moved to the AFK channel, where nobody can talk.</p>

      {:else if tab === 'roles'}
        <div class="roles">
          <div class="role-list">
            <button class="new" disabled={busy} onclick={newRole}><Icon name="plus" size={14} /> Create role</button>
            {#each roles as r (r.id)}
              <button class="role-item" class:active={r.id === selectedRole} onclick={() => pickRole(r)}>
                <span class="swatch" style:background={r.color || 'var(--text-3)'}></span>
                <span class="rname">{r.name}</span>
                {#if r.id !== 1}<span class="count">{memberCount(r.id)}</span>{/if}
              </button>
            {/each}
          </div>
          {#if role && draft}
            {@const editable = mayManage(role.perms)}
            <div class="editor">
              <h3>Edit role — {role.name}</h3>
              {#if !editable}
                <p class="note">You can't change this role: it has permissions you don't have.</p>
              {/if}
              {#if role.id === 1}
                <p class="note">@everyone is every member. Its permissions are the baseline everyone gets.</p>
              {/if}
              <div class="row">
                <label class="grow">Name
                  <input bind:value={draft.name} maxlength="32" disabled={!editable || role.id === 1} />
                </label>
                <label>Color
                  <span class="color">
                    <input type="color" value={draft.color || '#99aab5'} disabled={!editable}
                      oninput={(e) => (draft.color = e.currentTarget.value)} />
                    {#if draft.color}<button class="link" disabled={!editable} onclick={() => (draft.color = '')}>none</button>{/if}
                  </span>
                </label>
              </div>
              <div class="perms">
                {#each PERM_INFO as p}
                  {#if p.group}
                    <h4>{p.group}</h4>
                  {:else}
                    {@const on = (draft.perms & p.bit) !== 0}
                    {@const allowed = editable && (isAdmin || (p.bit !== P.ADMIN && (me.perms & p.bit) !== 0))}
                    <label class="perm" class:disabled={!allowed}>
                      <span>
                        <strong>{p.name}</strong>
                        {#if p.desc}<small>{p.desc}</small>{/if}
                      </span>
                      <input type="checkbox" class="switch" checked={on} disabled={!allowed}
                        onchange={() => togglePerm(p.bit)} />
                    </label>
                  {/if}
                {/each}
              </div>
              <div class="actions">
                {#if role.id !== 1}
                  <button class="danger-btn" disabled={!editable || busy} onclick={removeRole}>Delete role</button>
                {/if}
                <span class="spacer"></span>
                {#if dirty}
                  <button class="link" onclick={() => pickRole(role)}>Reset</button>
                  <button disabled={busy || !draft.name.trim()} onclick={saveRole}>Save changes</button>
                {/if}
              </div>
            </div>
          {/if}
        </div>

      {:else if tab === 'members'}
        <h3>Members — {users.length}</h3>
        <input class="search" placeholder="Search members" bind:value={memberQuery} />
        <div class="members">
          {#each shownUsers as u (u.id)}
            <div class="member">
              <Avatar id={u.id} />
              <strong>{nameOf(u.id)}{#if u.invitedBy}<small class="by">invited by {nameOf(u.invitedBy)}</small>{/if}</strong>
              <div class="chips">
                {#each roles.filter((r) => u.roles.includes(r.id)) as r (r.id)}
                  <span class="chip">
                    <span class="swatch" style:background={r.color || 'var(--text-3)'}></span>{r.name}
                    {#if mayManage(r.perms)}
                      <button class="icon" title="Remove {r.name} from {nameOf(u.id)}" disabled={busy}
                        onclick={() => run(() => api.setUserRole(u.id, r.id, false))}><Icon name="x" size={11} /></button>
                    {/if}
                  </span>
                {/each}
                {#if assignable.some((r) => !u.roles.includes(r.id) && mayManage(r.perms))}
                  <select aria-label="Add a role to {nameOf(u.id)}" disabled={busy}
                    onchange={(e) => {
                      const id = Number(e.currentTarget.value);
                      e.currentTarget.value = '';
                      if (id) run(() => api.setUserRole(u.id, id, true));
                    }}>
                    <option value="">+ role</option>
                    {#each assignable.filter((r) => !u.roles.includes(r.id) && mayManage(r.perms)) as r (r.id)}
                      <option value={r.id}>{r.name}</option>
                    {/each}
                  </select>
                {/if}
              </div>
              {#if isAdmin && u.id !== me.id}
                <button class="link" disabled={busy} title="Make a one-time code {nameOf(u.id)} can use to set a new password"
                  onclick={() => run(async () => (resetFor = await api.makePasswordReset(u.id)))}>Reset password</button>
              {/if}
              {#if (me.perms & P.KICK_MEMBERS) && u.id !== me.id && (isAdmin || !u.roles.some((id) => (roles.find((r) => r.id === id)?.perms ?? 0) & P.ADMIN))}
                <button class="link danger" disabled={busy} title="Remove {nameOf(u.id)} from the server. Their messages stay; they'd need a new invite."
                  onclick={() => { if (kickArmed === u.id) { kickArmed = null; run(() => api.kick(u.id)); } else kickArmed = u.id; }}>
                  {kickArmed === u.id ? 'Click again to kick' : 'Kick'}</button>
              {/if}
            </div>
            {#if resetFor?.user === u.id}
              <div class="fresh reset">
                <span>Reset code for <strong>{nameOf(u.id)}</strong>, valid 24 hours. They enter it under "Forgot your password?" when signing in.</span>
                <code class="bigcode">{resetFor.code}</code>
                <button onclick={() => copy(resetFor.code)}>{copied === resetFor.code ? 'Copied' : 'Copy'}</button>
              </div>
            {/if}
          {/each}
        </div>

      {:else if tab === 'health'}
        <HealthPanel />

      {:else if tab === 'invites'}
        <h3>Invites</h3>
        <p class="note">Nobody can sign up without a code. Make one and send it to the person you're inviting.</p>
        <div class="make">
          <label>Expires
            <select bind:value={newExpiry}>
              <option value={1}>in 1 hour</option>
              <option value={24}>in 1 day</option>
              <option value={24 * 7}>in 7 days</option>
              <option value={24 * 30}>in 30 days</option>
              <option value={0}>never</option>
            </select>
          </label>
          <label>Uses
            <select bind:value={newUses}>
              <option value={1}>1 person</option>
              <option value={5}>5 people</option>
              <option value={10}>10 people</option>
              <option value={25}>25 people</option>
              <option value={0}>unlimited</option>
            </select>
          </label>
          <button disabled={busy} onclick={makeInvite}>Create invite</button>
        </div>
        {#if justMade}
          <div class="fresh">
            <span class="bigcode">{justMade}</span>
            <button onclick={() => copy(justMade)}>{copied === justMade ? 'Copied' : 'Copy code'}</button>
            <button disabled={!linkAddress.trim()} onclick={() => copy(inviteLink(justMade))}>{copied === inviteLink(justMade) ? 'Copied' : 'Copy invite link'}</button>
          </div>
        {/if}
        <label class="link-addr">Server address for invite links
          <input bind:value={linkAddress} placeholder="203.0.113.7:8443" spellcheck="false" onchange={saveLinkAddress} />
        </label>
        {#if localAddress}
          <p class="warn">That's an address on your own network, so friends elsewhere can't reach it. Put your public IP here (plus :8443), or set <code>publicAddress</code> in hearth.json.</p>
        {:else}
          <p class="note">Invite links open the Hearth desktop app, add this server and fill in the code. Friends without the app can use the code instead.</p>
        {/if}

        <h4>Active invites — {invites.length}</h4>
        <div class="invites">
          {#each invites as inv (inv.code)}
            <div class="invite">
              <code>{inv.code}</code>
              <span class="meta">
                {inv.maxUses ? `${inv.uses} of ${inv.maxUses} used` : `${inv.uses} used`} · {fmtWhen(inv.expiresAt)} · by {nameOf(inv.createdBy)}
              </span>
              <button class="link" onclick={() => copy(inv.code)}>{copied === inv.code ? 'Copied' : 'Copy code'}</button>
              <button class="link" disabled={!linkAddress.trim()} onclick={() => copy(inviteLink(inv.code))}>{copied === inviteLink(inv.code) ? 'Copied' : 'Copy link'}</button>
              <button class="icon" title="Revoke" disabled={busy} onclick={() => revoke(inv)}><Icon name="x" size={14} /></button>
            </div>
          {:else}
            <p class="note">No active invites.</p>
          {/each}
        </div>

      {:else if tab === 'channels'}
        <h3>Channel access</h3>
        <p class="note">Public channels are open to everyone. Private ones are only shown to the roles you tick (and administrators).</p>
        <div class="chans">
          {#each channels.filter((c) => !c.parentId) as ch (ch.id)}
            {@const d = chanDraft(ch)}
            <div class="chan">
              <div class="chan-head">
                <Icon name={ch.kind === 'text' ? 'hash' : 'speaker'} size={16} />
                <strong>{ch.name}</strong>
                <label class="private">
                  Private
                  <input type="checkbox" class="switch" checked={d.private}
                    onchange={(e) => editChan(ch, { private: e.currentTarget.checked })} />
                </label>
              </div>
              {#if d.private}
                <div class="chan-roles">
                  {#each assignable as r (r.id)}
                    <label class="check">
                      <input type="checkbox" checked={d.roles.includes(r.id)}
                        onchange={(e) => editChan(ch, {
                          roles: e.currentTarget.checked ? [...d.roles, r.id] : d.roles.filter((x) => x !== r.id),
                        })} />
                      <span class="swatch" style:background={r.color || 'var(--text-3)'}></span>{r.name}
                    </label>
                  {/each}
                  {#if !d.roles.length}<span class="note">No roles ticked: only administrators will see it.</span>{/if}
                </div>
              {/if}
              {#if chanDirty(ch)}
                <div class="actions">
                  <span class="spacer"></span>
                  <button class="link" onclick={() => delete chanDrafts[ch.id]}>Reset</button>
                  <button disabled={busy} onclick={() => saveChan(ch)}>Save</button>
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </section>
  </div>
</div>

<style>
  .backdrop { position: fixed; inset: 0; z-index: 30; background: rgb(0 0 0 / 0.6); display: grid; place-items: center; }
  .dialog {
    width: min(920px, 94vw);
    height: min(680px, 90vh);
    display: flex;
    background: var(--bg-2);
    border-radius: 12px;
    overflow: hidden;
    box-shadow: 0 20px 60px rgb(0 0 0 / 0.5);
  }
  nav { width: 200px; flex: none; background: var(--bg-1); padding: 20px 10px; display: flex; flex-direction: column; gap: 2px; }
  nav h2 { font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-2); margin: 0 10px 8px; }
  nav button { text-align: left; background: none; padding: 7px 10px; border-radius: 6px; color: var(--text-1); }
  nav button:hover { background: var(--bg-3); }
  nav button.active { background: var(--bg-4); color: var(--text-0); }
  section { flex: 1; min-width: 0; padding: 20px 24px; overflow-y: auto; position: relative; display: flex; flex-direction: column; }
  .close { position: absolute; top: 14px; right: 14px; }
  h3 { margin: 0 0 12px; font-size: 18px; }
  h4 { margin: 16px 0 4px; font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-2); }
  .note { color: var(--text-2); font-size: 13px; margin: 0 0 12px; }
  .error { background: rgb(229 72 77 / 0.15); color: var(--danger); padding: 8px 12px; border-radius: 6px; margin: 0 40px 12px 0; font-size: 13px; }
  .swatch { width: 10px; height: 10px; border-radius: 50%; flex: none; display: inline-block; }

  .roles { display: flex; gap: 20px; min-height: 0; flex: 1; }
  .role-list { width: 190px; flex: none; display: flex; flex-direction: column; gap: 2px; }
  .new { display: flex; align-items: center; gap: 6px; justify-content: center; margin-bottom: 8px; }
  .role-item { display: flex; align-items: center; gap: 8px; background: none; padding: 7px 8px; border-radius: 6px; text-align: left; color: var(--text-1); }
  .role-item:hover { background: var(--bg-3); }
  .role-item.active { background: var(--bg-4); color: var(--text-0); }
  .rname { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .count { font-size: 11px; color: var(--text-3); }
  .editor { flex: 1; min-width: 0; }
  .row { display: flex; gap: 16px; align-items: flex-end; }
  .grow { flex: 1; }
  label { display: flex; flex-direction: column; gap: 6px; font-size: 12px; font-weight: 600; color: var(--text-2); }
  .color { display: flex; align-items: center; gap: 8px; height: 36px; }
  .color input { width: 44px; height: 32px; padding: 0; border: none; background: none; }
  .perm { flex-direction: row; justify-content: space-between; align-items: center; gap: 16px; padding: 10px 0; border-bottom: 1px solid var(--bg-3); font-weight: normal; }
  .perm span { display: flex; flex-direction: column; gap: 2px; }
  .perm strong { color: var(--text-0); font-size: 14px; font-weight: 500; }
  .perm small { color: var(--text-2); font-size: 12px; }
  .perm.disabled { opacity: 0.5; }
  .switch { appearance: none; width: 36px; height: 20px; border-radius: 10px; background: var(--bg-4); position: relative; cursor: pointer; flex: none; padding: 0; border: none; }
  .switch::after { content: ''; position: absolute; top: 2px; left: 2px; width: 16px; height: 16px; border-radius: 50%; background: white; transition: left 0.15s; }
  .switch:checked { background: var(--accent); }
  .switch:checked::after { left: 18px; }
  .switch:disabled { cursor: not-allowed; }
  .actions { display: flex; align-items: center; gap: 10px; margin-top: 16px; }
  .rename { display: flex; gap: 10px; align-items: flex-end; max-width: 460px; margin-bottom: 8px; }
  .afk { display: flex; gap: 10px; align-items: flex-end; max-width: 460px; margin-bottom: 8px; }
  .afk select { width: 100%; }
  .spacer { flex: 1; }
  .link { background: none; color: var(--text-1); padding: 4px; }
  .link.danger { color: var(--danger); }
  .link:hover { text-decoration: underline; }
  .danger-btn { background: none; color: var(--danger); border: 1px solid var(--danger); }
  .danger-btn:hover:not(:disabled) { background: var(--danger); color: white; }

  .search { margin-bottom: 12px; }
  .members { display: flex; flex-direction: column; }
  .member { display: flex; align-items: center; gap: 10px; padding: 8px 4px; border-bottom: 1px solid var(--bg-3); }
  .member strong { min-width: 120px; }
  .member :global(.avatar) { width: 28px; height: 28px; font-size: 12px; }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
  .chip { display: inline-flex; align-items: center; gap: 6px; background: var(--bg-3); border-radius: 12px; padding: 2px 4px 2px 8px; font-size: 12px; }
  .chip .icon { padding: 2px; }
  .chips select { font-size: 12px; padding: 2px 6px; background: var(--bg-3); color: var(--text-1); border: 1px dashed var(--bg-4); border-radius: 12px; }

  .make { display: flex; gap: 12px; align-items: flex-end; margin-bottom: 12px; }
  .link-addr { max-width: 360px; margin-top: 8px; }
  .warn { color: var(--warn); font-size: 12px; margin: 6px 0 0; }
  .make select { padding: 7px 8px; background: var(--bg-1); color: var(--text-0); border: 1px solid var(--bg-4); border-radius: 6px; }
  .fresh { display: flex; align-items: center; gap: 12px; background: var(--bg-1); border: 1px solid var(--accent); border-radius: 8px; padding: 12px 16px; margin-bottom: 8px; }
  .update { background: var(--bg-1); border: 1px solid var(--ok); border-radius: 10px; padding: 12px 14px; margin: 0 36px 18px 0; font-size: 14px; }
  .update p { margin: 6px 0 0; color: var(--text-2); font-size: 13px; line-height: 1.5; }
  .update a { color: var(--accent); }
  .bigcode { font-family: ui-monospace, monospace; font-size: 22px; letter-spacing: 0.12em; flex: 1; user-select: all; }
  .invites { display: flex; flex-direction: column; }
  .invite { display: flex; align-items: center; gap: 12px; padding: 8px 4px; border-bottom: 1px solid var(--bg-3); }
  .invite code { font-size: 15px; letter-spacing: 0.08em; user-select: all; }
  .invite .meta { flex: 1; color: var(--text-2); font-size: 12px; }
  .by { display: block; font-weight: normal; font-size: 11px; color: var(--text-3); }
  .chans { display: flex; flex-direction: column; gap: 8px; }
  .chan { background: var(--bg-1); border-radius: 8px; padding: 10px 12px; }
  .chan-head { display: flex; align-items: center; gap: 8px; color: var(--text-2); }
  .chan-head strong { color: var(--text-0); }
  .private { margin-left: auto; flex-direction: row; align-items: center; gap: 8px; font-weight: normal; font-size: 13px; }
  .chan-roles { display: flex; flex-wrap: wrap; gap: 6px 16px; margin-top: 10px; padding-left: 24px; }
  .check { flex-direction: row; align-items: center; gap: 6px; font-weight: normal; font-size: 13px; color: var(--text-1); }
  .chan .actions { margin-top: 8px; }
  @media (max-width: 700px) {
    .dialog { width: 100vw; height: 100dvh; border-radius: 0; flex-direction: column; }
    nav { width: auto; flex-direction: row; overflow-x: auto; padding: 8px 48px 8px 8px; gap: 4px; }
    nav h2 { display: none; }
    nav button { white-space: nowrap; }
    section { padding: 16px; }
    .roles { flex-direction: column; }
    .role-list { width: auto; }
    .rename, .afk { flex-wrap: wrap; }
  }
</style>
