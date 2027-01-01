// node --test desktop/global-keys.test.js   (no packages needed: the hook is faked)
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { createGlobalKeys, parseCombo } = require('./global-keys.js');

const KEYS = { V: 47, M: 50, F8: 66, Backquote: 41, Numpad1: 79 };

function setup(binds, inVoice = true) {
  const hook = Object.assign(new EventEmitter(), {
    runs: 0,
    start() { this.runs++; },
    stop() { this.runs--; },
  });
  const s = { hook, log: [], focused: false };
  s.keys = createGlobalKeys({
    lib: { uIOhook: hook, UiohookKey: KEYS },
    pageHasFocus: () => s.focused,
    onTalk: (held) => s.log.push(held ? 'talk' : 'quiet'),
    onToggle: (a) => s.log.push(a),
  });
  s.binds = { mute: '', deafen: '', ptt: '', pushToTalk: false, ...binds };
  s.keys.update(s.binds, inVoice);
  return s;
}

test('combos', () => {
  assert.equal(parseCombo('`', KEYS).id, 'k41');
  assert.equal(parseCombo('num1', KEYS).id, 'k79');
  assert.deepEqual(parseCombo('Ctrl+Mouse5', KEYS), { id: 'm5', ctrl: true, alt: false, shift: false, meta: false });
  assert.equal(parseCombo('', KEYS), null);
  assert.equal(parseCombo('constructor', KEYS), null);
});

test('push to talk: press, repeats, release, with an extra modifier', () => {
  const { hook, log } = setup({ ptt: 'V', pushToTalk: true });
  for (let i = 0; i < 3; i++) hook.emit('keydown', { keycode: 47, shiftKey: true });
  hook.emit('keydown', { keycode: 50 });
  hook.emit('keyup', { keycode: 47 });
  assert.deepEqual(log, ['talk', 'quiet']);
});

test('push to talk on a side mouse button', () => {
  const { hook, log } = setup({ ptt: 'Mouse4', pushToTalk: true });
  hook.emit('mousedown', { button: 1 });
  hook.emit('mousedown', { button: 4 });
  hook.emit('mouseup', { button: 4 });
  assert.deepEqual(log, ['talk', 'quiet']);
});

test('the page handles presses while it has focus, but a release always counts', () => {
  const s = setup({ ptt: 'V', mute: 'M', pushToTalk: true });
  s.focused = true;
  s.hook.emit('keydown', { keycode: 47 });
  s.hook.emit('keydown', { keycode: 50 });
  assert.deepEqual(s.log, []);
  s.focused = false;
  s.hook.emit('keyup', { keycode: 47 });
  assert.deepEqual(s.log, ['quiet']);
});

test('mute and deafen: once per press, exact modifiers', () => {
  const { hook, log } = setup({ mute: 'M', deafen: 'Ctrl+M' });
  hook.emit('keydown', { keycode: 50 });
  hook.emit('keydown', { keycode: 50 });
  hook.emit('keyup', { keycode: 50 });
  hook.emit('keydown', { keycode: 50, ctrlKey: true });
  assert.deepEqual(log, ['mute', 'deafen']);
});

test('the hook runs only in voice with a keybind, and stopping lets go', () => {
  const s = setup({ ptt: 'V', pushToTalk: true }, false);
  assert.equal(s.hook.runs, 0);
  s.keys.update(s.binds, true);
  s.keys.update(s.binds, true);
  assert.equal(s.hook.runs, 1);
  s.hook.emit('keydown', { keycode: 47 });
  s.keys.update(s.binds, false);
  assert.equal(s.hook.runs, 0);
  assert.deepEqual(s.log, ['talk', 'quiet']);
  s.keys.update({ ...s.binds, pushToTalk: false }, true);
  assert.equal(s.hook.runs, 0);
});

test('lock silences a held key until a new physical press', () => {
  const { hook, keys, log } = setup({ ptt: 'V', pushToTalk: true });
  const key = { keycode: 47 };
  hook.emit('keydown', key);
  keys.letGo();
  hook.emit('keydown', key);
  assert.deepEqual(log, ['talk', 'quiet']);
  hook.emit('keyup', key);
  hook.emit('keydown', key);
  assert.deepEqual(log, ['talk', 'quiet', 'quiet', 'talk']);
});
