// Keybinds for mute, deafen and push to talk. Saved in this browser, or in the
// desktop app, where every server shares them.
//
// Combos are written like Electron accelerators ("Ctrl+Shift+M", "F8", "`"),
// plus "Mouse4" / "Mouse5" for side mouse buttons. In the browser they work
// while Hearth has focus. In the desktop app they also work while another
// program, like a game, has focus and you're in voice (desktop/global-keys.js).

const STORE = 'hearth.keybinds';

export const binds = $state({ mute: '', deafen: '', ptt: '', pushToTalk: false });
try {
  Object.assign(binds, JSON.parse(localStorage.getItem(STORE) || '{}'));
} catch {}

// hook: the desktop app watches the keys while another program has focus. If it
// can't, registered lists the actions it made global shortcuts instead.
export const globalState = $state({ registered: [], failed: [], hook: false });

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

const desktop = () => (window.hearthDesktop?.getKeybinds ? window.hearthDesktop : null);
let voiceRef = null;

// The desktop app's answer: { binds, global: { registered, failed, hook } }
function fromDesktop(r) {
  if (!r) return;
  Object.assign(binds, r.binds);
  Object.assign(globalState, { registered: [], failed: [], hook: false }, r.global);
  voiceRef?.setPushToTalk(binds.pushToTalk && !!binds.ptt);
}

export function save() {
  const d = desktop();
  if (d) d.setKeybinds({ ...binds }).then(fromDesktop).catch(() => {});
  else localStorage.setItem(STORE, JSON.stringify(binds));
}

// Set while the settings dialog is recording a new combo, so it doesn't fire.
export const capture = { active: false };

/** Start listening. Returns a function that stops. */
export function installKeybinds(voice) {
  voiceRef = voice;
  voice.setPushToTalk(binds.pushToTalk && !!binds.ptt);
  const toggles = { mute: () => voice.toggleMute(), deafen: () => voice.toggleDeafen() };
  // In the desktop app, a server page that isn't in voice passes push to talk
  // on to the server that is.
  let passedOn = false;
  const talk = (held) => {
    const d = desktop();
    if (held && d && voice.channelId === null) {
      passedOn = true;
      d.pushToTalk(true);
    } else if (!held && passedOn) {
      passedOn = false;
      d?.pushToTalk(false);
    } else voice.setTalking(held);
  };

  const down = (e) => {
    if (capture.active) return;
    const combo = comboFromEvent(e);
    if (!combo) return;
    // A plain key would also type; leave it alone while typing.
    if (typing(e) && !hasModifier(combo) && !/^(F\d+|Mouse\d)$/.test(combo)) return;
    if (binds.pushToTalk && binds.ptt && combo === binds.ptt) {
      e.preventDefault();
      if (!e.repeat) talk(true);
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
    if (!binds.pushToTalk || !binds.ptt || (!voice.talking && !passedOn)) return;
    const key = e.type.startsWith('mouse') ? comboFromEvent(e) : keyName(e.code);
    if (key && keyOf(binds.ptt) === keyOf(key)) talk(false);
  };
  // Never leave the mic stuck on. The desktop app's hook still sees the release,
  // so there you can switch windows mid-sentence.
  const blur = () => {
    if (globalState.hook) passedOn = false;
    else talk(false);
  };

  window.addEventListener('keydown', down);
  window.addEventListener('keyup', up);
  window.addEventListener('mousedown', down);
  window.addEventListener('mouseup', up);
  window.addEventListener('blur', blur);
  const d = desktop();
  const offs = [];
  if (d) {
    d.getKeybinds().then(fromDesktop).catch(() => {});
    offs.push(d.onKeybinds(fromDesktop));
    offs.push(d.onShortcut((action) => toggles[action]?.()));
    // Push to talk pressed while another program or another server is on screen.
    offs.push(d.onPushToTalk((held) => voice.setTalking(!!held)));
  }
  return () => {
    window.removeEventListener('keydown', down);
    window.removeEventListener('keyup', up);
    window.removeEventListener('mousedown', down);
    window.removeEventListener('mouseup', up);
    window.removeEventListener('blur', blur);
    offs.forEach((off) => off());
  };
}

/** Apply a changed push-to-talk setting right away. */
export function applyPushToTalk() {
  voiceRef?.setPushToTalk(binds.pushToTalk && !!binds.ptt);
}
