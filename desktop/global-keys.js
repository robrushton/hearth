// Keybinds that work while another program, like a game, has focus.
//
// uiohook-napi installs a system-wide keyboard and mouse hook inside this
// process. It sees presses and releases without taking them away from the
// program you're using. A hook sees every key, so it runs only while you're in
// voice with a keybind set, and anything that isn't a bound key is dropped here:
// nothing is stored or sent.

const REPEAT_MS = 1100; // longer than Windows' longest key-repeat delay

// Names used in combos (web/src/lib/keybinds.svelte.js) that differ from uiohook's.
const NAMES = {
  '`': 'Backquote', '-': 'Minus', '=': 'Equal', '[': 'BracketLeft', ']': 'BracketRight', '\\': 'Backslash',
  ';': 'Semicolon', "'": 'Quote', ',': 'Comma', '.': 'Period', '/': 'Slash',
  Up: 'ArrowUp', Down: 'ArrowDown', Left: 'ArrowLeft', Right: 'ArrowRight',
  numadd: 'NumpadAdd', numsub: 'NumpadSubtract', nummult: 'NumpadMultiply', numdiv: 'NumpadDivide', numdec: 'NumpadDecimal',
};

/** "Ctrl+Shift+M" -> { id, ctrl, alt, shift, meta }, or null if it can't be bound. */
function parseCombo(combo, keys) {
  if (!combo || typeof combo !== 'string') return null;
  const parts = combo.split('+');
  const key = parts.pop();
  const mouse = /^Mouse([45])$/.exec(key);
  const name = NAMES[key] ?? (/^num\d$/.test(key) ? `Numpad${key[3]}` : key);
  const code = Object.hasOwn(keys, name) ? keys[name] : undefined;
  if (!mouse && code === undefined) return null;
  return {
    id: mouse ? `m${mouse[1]}` : `k${code}`,
    ctrl: parts.includes('Ctrl'),
    alt: parts.includes('Alt'),
    shift: parts.includes('Shift'),
    meta: parts.includes('Super'),
  };
}

/**
 * lib: uiohook-napi. pageHasFocus(): a Hearth page is getting the keys itself.
 * onTalk(held): push to talk. onToggle('mute' | 'deafen').
 */
function createGlobalKeys({ lib, pageHasFocus, onTalk, onToggle }) {
  const { uIOhook, UiohookKey } = lib;
  let binds = { ptt: null, mute: null, deafen: null };
  let running = false;
  let held = false;
  const downAt = new Map(); // bound key -> when it was last reported down

  function press(id, e) {
    if (![binds.ptt, binds.mute, binds.deafen].some((b) => b?.id === id)) return;
    // A lock or suspend forces release. Auto-repeat must not reopen the
    // mic until the physical key has come up, even after a long sleep.
    if (id === binds.ptt?.id && downAt.has(id)) return;
    const now = Date.now();
    const repeat = now - (downAt.get(id) ?? -Infinity) < REPEAT_MS;
    downAt.set(id, now);
    if (pageHasFocus()) return;
    const { ptt } = binds;
    // Extra modifiers are fine for push to talk: you may be holding Shift to sprint.
    if (ptt?.id === id && (!ptt.ctrl || e.ctrlKey) && (!ptt.alt || e.altKey) && (!ptt.shift || e.shiftKey) && (!ptt.meta || e.metaKey)) {
      if (!held) onTalk((held = true));
      return;
    }
    if (repeat) return;
    for (const action of ['mute', 'deafen']) {
      const b = binds[action];
      if (b?.id === id && b.ctrl === !!e.ctrlKey && b.alt === !!e.altKey && b.shift === !!e.shiftKey && b.meta === !!e.metaKey) onToggle(action);
    }
  }

  function release(id) {
    downAt.delete(id);
    // Also when the page took the press: focus may have moved while it was held.
    if (binds.ptt?.id === id) letGo();
  }

  function letGo() {
    held = false;
    onTalk(false);
  }

  uIOhook.on('keydown', (e) => press(`k${e.keycode}`, e));
  uIOhook.on('keyup', (e) => release(`k${e.keycode}`));
  uIOhook.on('mousedown', (e) => press(`m${e.button}`, e));
  uIOhook.on('mouseup', (e) => release(`m${e.button}`));

  return {
    /** Use these combos; the hook runs only if there are any and you're in voice. */
    update(keybinds, inVoice) {
      const next = {
        ptt: keybinds.pushToTalk ? parseCombo(keybinds.ptt, UiohookKey) : null,
        mute: parseCombo(keybinds.mute, UiohookKey),
        deafen: parseCombo(keybinds.deafen, UiohookKey),
      };
      if (held && next.ptt?.id !== binds.ptt?.id) letGo();
      binds = next;
      const want = inVoice && !!(next.ptt || next.mute || next.deafen);
      if (want === running) return;
      if (want) uIOhook.start();
      else this.stop();
      running = want;
    },
    /** The release may never arrive (locked screen): don't leave the mic on. */
    letGo,
    stop() {
      if (!running) return;
      running = false;
      if (held) letGo();
      downAt.clear();
      uIOhook.stop();
    },
  };
}

module.exports = { createGlobalKeys, parseCombo };
