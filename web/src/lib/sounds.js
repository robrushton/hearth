// Short UI tones made with Web Audio, so there are no sound files to ship.
// join / leave: two notes up / down. streamStart / streamEnd: four quick notes up / down.
// mention: a short high ping. message: one soft note.

let ctx = null;

function audio() {
  ctx ??= new AudioContext();
  if (ctx.state === 'suspended') ctx.resume().catch(() => {});
  return ctx;
}

// Notes play back to back: each is `len` seconds with a soft attack and release.
function play(freqs, len, volume = 0.12) {
  try {
    const ac = audio();
    const out = ac.createGain();
    out.gain.value = volume;
    out.connect(ac.destination);
    let t = ac.currentTime + 0.01;
    for (const f of freqs) {
      const osc = ac.createOscillator();
      const env = ac.createGain();
      osc.type = 'sine';
      osc.frequency.value = f;
      env.gain.setValueAtTime(0, t);
      env.gain.linearRampToValueAtTime(1, t + 0.012);
      env.gain.setValueAtTime(1, t + len * 0.6);
      env.gain.exponentialRampToValueAtTime(0.001, t + len);
      osc.connect(env).connect(out);
      osc.start(t);
      osc.stop(t + len + 0.02);
      t += len;
    }
    setTimeout(() => out.disconnect(), (t - ac.currentTime + 0.1) * 1000);
  } catch {
    // no audio output available; sounds are optional
  }
}

const JOIN = [523.25, 783.99]; // C5 -> G5
const STREAM = [523.25, 659.25, 783.99, 1046.5]; // C5 E5 G5 C6

// Someone's own entrance / exit sound, when they picked one. Returns true
// when it played, so the chime is skipped.
let custom = () => false;
export function setPersonalSounds(fn) {
  custom = fn;
}

export const sounds = {
  personJoined: (name) => custom(name, 'join') || play(JOIN, 0.11),
  personLeft: (name) => custom(name, 'leave') || play([...JOIN].reverse(), 0.11),
  join: () => play(JOIN, 0.11),
  leave: () => play([...JOIN].reverse(), 0.11),
  streamStart: () => play(STREAM, 0.065, 0.1),
  streamEnd: () => play([...STREAM].reverse(), 0.065, 0.1),
  mention: () => play([987.77, 1318.51], 0.09, 0.1), // B5 -> E6: someone @mentioned you
  message: () => play([783.99], 0.1, 0.06), // G5, soft: a new message ("All messages" setting)
};
