<script>
  import Icon from './Icon.svelte';
  import { binds, globalState, capture, comboFromEvent, save, applyPushToTalk } from '../lib/keybinds.svelte.js';
  import { audio, saveAudio, captureOptions, microphones } from '../lib/audio-settings.svelte.js';

  let { onClose, onAudioChange = () => {} } = $props();

  // Microphone
  let mics = $state([]);
  $effect(() => {
    const load = () => microphones().then((m) => (mics = m)).catch(() => {});
    load();
    navigator.mediaDevices.addEventListener('devicechange', load);
    return () => navigator.mediaDevices.removeEventListener('devicechange', load);
  });
  function setAudio(key, value) {
    audio[key] = value;
    saveAudio();
    onAudioChange();
    if (testing) startTest(); // hear the difference straight away
  }
  const PROCESSING = [
    { key: 'noiseSuppression', label: 'Noise suppression', desc: 'Filters out steady background noise: fans, keyboards, hum.' },
    { key: 'echoCancellation', label: 'Echo cancellation', desc: "Stops others hearing themselves through your speakers. Leave on unless you use headphones and it clips your voice." },
    { key: 'autoGainControl', label: 'Automatic gain', desc: 'Evens out your volume when you move nearer or farther from the mic.' },
  ];

  // Mic test: a level meter from a separate capture with the same settings.
  let testing = $state(false);
  let level = $state(0);
  let testError = $state('');
  let test = null; // { stream, ctx, raf }
  function stopTest() {
    if (!test) return;
    cancelAnimationFrame(test.raf);
    test.stream.getTracks().forEach((t) => t.stop());
    test.ctx.close();
    test = null;
    level = 0;
  }
  async function startTest() {
    stopTest();
    testing = true;
    testError = '';
    try {
      const o = captureOptions();
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: { ...o, deviceId: o.deviceId ? { exact: o.deviceId } : undefined },
      });
      if (!testing) return stream.getTracks().forEach((t) => t.stop());
      mics = await microphones(); // labels appear once permission is given
      const ctx = new AudioContext();
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 512;
      ctx.createMediaStreamSource(stream).connect(analyser);
      const buf = new Float32Array(analyser.fftSize);
      test = { stream, ctx, raf: 0 };
      const tick = () => {
        analyser.getFloatTimeDomainData(buf);
        let sum = 0;
        for (const v of buf) sum += v * v;
        const db = 20 * Math.log10(Math.sqrt(sum / buf.length) + 1e-8); // -160..0
        level = Math.max(0, Math.min(1, (db + 60) / 60));
        test.raf = requestAnimationFrame(tick);
      };
      tick();
    } catch (e) {
      testing = false;
      testError = `Couldn't open the microphone: ${e.message}`;
    }
  }
  function toggleTest() {
    if (testing) {
      testing = false;
      stopTest();
    } else startTest();
  }
  $effect(() => () => stopTest());

  const desktop = !!window.hearthDesktop?.getKeybinds;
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

    <h3>Microphone</h3>
    <div class="bind">
      <span>Input device</span>
      <select class="device" value={audio.deviceId} onchange={(e) => setAudio('deviceId', e.currentTarget.value)}>
        <option value="">System default</option>
        {#each mics.filter((m) => m.deviceId && m.deviceId !== 'default') as m (m.deviceId)}
          <option value={m.deviceId}>{m.label || 'Microphone'}</option>
        {/each}
      </select>
    </div>
    {#each PROCESSING as p (p.key)}
      <label class="switch-row">
        <span><strong>{p.label}</strong><small>{p.desc}</small></span>
        <input type="checkbox" class="switch" checked={audio[p.key]} onchange={(e) => setAudio(p.key, e.currentTarget.checked)} />
      </label>
    {/each}
    <div class="mic-test">
      <button onclick={toggleTest}>{testing ? 'Stop test' : 'Test mic'}</button>
      <div class="meter" aria-label="Microphone level"><div class="fill" style:width="{Math.round(level * 100)}%"></div></div>
    </div>
    {#if testError}<p class="error">{testError}</p>{/if}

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
      {#if globalState.hook}
        While you're in voice, these work even when another app, like a game, has focus, and the other app still gets the key.
        If a game runs as administrator, Hearth has to as well.
      {:else if desktop}
        Mute and deafen keys work even while another app, like a game, has focus. Push to talk works only while the Hearth window is focused.
      {:else}
        In the browser, keybinds work only while this tab has focus. The desktop app makes them work everywhere.
      {/if}
      Side mouse buttons (Mouse4 / Mouse5) work too.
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
  .device { max-width: 260px; background: var(--bg-0); color: var(--text-1); border: 1px solid var(--bg-4); border-radius: 6px; padding: 5px 8px; font-size: 13px; }
  .mic-test { display: flex; align-items: center; gap: 12px; margin: 6px 0 4px; }
  .mic-test button { font-size: 13px; }
  .meter { flex: 1; height: 8px; border-radius: 4px; background: var(--bg-0); overflow: hidden; }
  .fill { height: 100%; background: var(--ok); transition: width 0.05s linear; }
  .dialog { max-height: 90vh; overflow-y: auto; }
</style>
