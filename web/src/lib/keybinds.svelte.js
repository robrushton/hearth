// Keybinds for mute, deafen and push to talk, saved in this browser / app.
//
// Combos are written like Electron accelerators ("Ctrl+Shift+M", "F8", "`"),
// plus "Mouse4" / "Mouse5" for side mouse buttons. In the browser they work
// while Hearth has focus. In the desktop app mute and deafen are also global
// (they work while you're in a game), via the app's global shortcuts; push to
// talk needs key-up events, which global shortcuts don't give, so it only
// works while the Hearth window has focus.

const STORE = 'hearth.keybinds';

export const binds = $state({ mute: '', deafen: '', ptt: '', pushToTalk: false });
try {
  Object.assign(binds, JSON.parse(localStorage.getItem(STORE) || '{}'));
} catch {}

// Which actions the desktop app registered as global shortcuts.
export const globalState = $state({ registered: [], failed: [] });

const CODE_NAMES = {
  Space: 'Space', Backquote: '`', Minus: '-', Equal: '=', BracketLeft: '[', BracketRight: ']', Backslash: '\\',
  Semicolon: ';', Quote: "'", Comma: ',', Period: '.', Slash: '/', ArrowUp: 'Up', ArrowDown: 'Down',
  ArrowLeft: 'Left', ArrowRight: 'Right', Insert: 'Insert', Delete: 'Delete', Home: 'Home', End: 'End',
  PageUp: 'PageUp', PageDown: 'PageDown', Enter: 'Enter', Tab: 'Tab', Backspace: 'Backspace',
  NumpadAdd: 'numadd', NumpadSubtract: 'numsub', NumpadMultiply: 'nummult', NumpadDivide: 'numdiv', NumpadDecimal: 'numdec',
};

/** The key part of a combo for a keyboard event, or '' for a lone modifier. */
export function keyName(code) {
  if (/^Key[A-Z]$/.test(code)) return code.slice(3);
  if (/^Digit\d$/.test(code)) return code.slice(5);
  if (/^F\d{1,2}$/.test(code)) return code;
  if (/^Numpad\d$/.test(code)) return 'num' + code.slice(6);
  return CODE_NAMES[code] ?? '';
}

export function comboFromEvent(e) {
  const key = e.type.startsWith('mouse') ? (e.button === 3 ? 'Mouse4' : e.button === 4 ? 'Mouse5' : '') : keyName(e.code);
  if (!key) return '';
  const mods = [];
  if (e.ctrlKey) mods.push('Ctrl');
  if (e.altKey) mods.push('Alt');
  if (e.shiftKey) mods.push('Shift');
  if (e.metaKey) mods.push('Super');
  return [...mods, key].join('+');
}

const keyOf = (combo) => combo.split('+').pop();
const hasModifier = (combo) => combo.includes('+');
const typing = (e) => e.target instanceof HTMLElement && (e.target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName));

export function save() {
  localStorage.setItem(STORE, JSON.stringify(binds));
  syncGlobal();
}

const desktop = () => window.hearthDesktop;
let voiceRef = null;

function syncGlobal() {
  const d = desktop();
  if (!d?.setShortcuts) return;
  d.setShortcuts({ mute: binds.mute, deafen: binds.deafen })
    .then((r) => Object.assign(globalState, r ?? { registered: [], failed: [] }))
    .catch(() => {});
}

// Set while the settings dialog is recording a new combo, so it doesn't fire.
export const capture = { active: false };

/** Start listening. Returns a function that stops. */
export function installKeybinds(voice) {
  voiceRef = voice;
  voice.setPushToTalk(binds.pushToTalk && !!binds.ptt);
  const toggles = { mute: () => voice.toggleMute(), deafen: () => voice.toggleDeafen() };

  const down = (e) => {
    if (capture.active) return;
    const combo = comboFromEvent(e);
    if (!combo) return;
    if (binds.pushToTalk && binds.ptt && combo === binds.ptt) {
      // A plain key as push to talk would also type; leave it alone while typing.
      if (typing(e) && !hasModifier(combo) && !/^(F\d+|Mouse\d)$/.test(combo)) return;
      e.preventDefault();
      if (!e.repeat) voice.setTalking(true);
      return;
    }
    if (e.repeat) return;
    for (const action of ['mute', 'deafen']) {
      if (binds[action] && combo === binds[action] && !globalState.registered.includes(action)) {
        e.preventDefault();
        toggles[action]();
      }
    }
  };
  const up = (e) => {
    if (!binds.pushToTalk || !binds.ptt || !voice.talking) return;
    const key = e.type.startsWith('mouse') ? comboFromEvent(e) : keyName(e.code);
    if (key && keyOf(binds.ptt) === keyOf(key)) voice.setTalking(false);
  };
  const blur = () => voice.setTalking(false); // never leave the mic stuck on

  window.addEventListener('keydown', down);
  window.addEventListener('keyup', up);
  window.addEventListener('mousedown', down);
  window.addEventListener('mouseup', up);
  window.addEventListener('blur', blur);
  const off = desktop()?.onShortcut?.((action) => toggles[action]?.());
  syncGlobal();
  return () => {
    window.removeEventListener('keydown', down);
    window.removeEventListener('keyup', up);
    window.removeEventListener('mousedown', down);
    window.removeEventListener('mouseup', up);
    window.removeEventListener('blur', blur);
    off?.();
    desktop()?.setShortcuts?.({ mute: '', deafen: '' }).catch(() => {});
  };
}

/** Apply a changed push-to-talk setting right away. */
export function applyPushToTalk() {
  voiceRef?.setPushToTalk(binds.pushToTalk && !!binds.ptt);
}
