// Soundboard: the server's sounds, playing them, and preparing uploads
// (decode, check the 5 second limit, cut a clip out of a longer file).

import { api } from './api.js';

export const MAX_SECONDS = 5;
const VOLUME_KEY = 'hearth.soundboardVolume';

export const board = $state({
  sounds: [],
  volume: Number(localStorage.getItem(VOLUME_KEY) ?? 0.6),
  recent: null, // { user, sound, at } — the last sound played in your channel
});

export async function loadSounds() {
  try {
    board.sounds = await api.sounds();
  } catch (e) {
    console.warn('could not load sounds', e);
  }
}

export function setBoardVolume(v) {
  board.volume = v;
  localStorage.setItem(VOLUME_KEY, String(v));
}

let ctx = null;
function audioCtx() {
  ctx ??= new AudioContext();
  if (ctx.state === 'suspended') ctx.resume().catch(() => {});
  return ctx;
}

const buffers = new Map(); // url -> Promise<AudioBuffer>
function bufferFor(url) {
  if (!buffers.has(url)) {
    const p = fetch(url)
      .then((r) => {
        if (!r.ok) throw new Error(`HTTP ${r.status}`);
        return r.arrayBuffer();
      })
      .then((b) => audioCtx().decodeAudioData(b));
    p.catch(() => buffers.delete(url)); // try again next time
    buffers.set(url, p);
  }
  return buffers.get(url);
}

/** Play a sound here, at the soundboard volume (scaled by `gain`). Returns a stop function. */
export async function playLocal(sound, gain = 1) {
  if (!sound) return () => {};
  try {
    const buf = await bufferFor(sound.url);
    const ac = audioCtx();
    const src = ac.createBufferSource();
    src.buffer = buf;
    const g = ac.createGain();
    g.gain.value = board.volume * gain;
    src.connect(g).connect(ac.destination);
    src.start();
    src.onended = () => g.disconnect();
    return () => src.stop();
  } catch (e) {
    console.warn('could not play sound', sound.name, e);
    return () => {};
  }
}

export const soundById = (id) => board.sounds.find((s) => s.id === id) ?? null;

// ---------- uploads ----------

/** Decode a chosen file, to show its length and let a clip be picked. */
export async function decodeFile(file) {
  const bytes = await file.arrayBuffer();
  return audioCtx().decodeAudioData(bytes.slice(0));
}

/** Cut [start, start+len) seconds out of a buffer as a mono 16-bit WAV. */
export function clipToWav(buf, start, len) {
  const rate = Math.min(buf.sampleRate, 44100);
  const from = Math.floor(start * buf.sampleRate);
  const srcLen = Math.min(buf.length - from, Math.floor(len * buf.sampleRate));
  const outLen = Math.floor((srcLen * rate) / buf.sampleRate);
  const chans = [...Array(buf.numberOfChannels)].map((_, i) => buf.getChannelData(i));
  const pcm = new Int16Array(outLen);
  const fade = Math.floor(rate * 0.01); // 10 ms in and out, so the cut doesn't click
  for (let i = 0; i < outLen; i++) {
    const at = from + Math.floor((i * buf.sampleRate) / rate);
    let v = 0;
    for (const c of chans) v += c[at];
    v /= chans.length;
    if (i < fade) v *= i / fade;
    if (outLen - i < fade) v *= (outLen - i) / fade;
    pcm[i] = Math.max(-1, Math.min(1, v)) * 0x7fff;
  }
  const out = new DataView(new ArrayBuffer(44 + pcm.byteLength));
  const str = (o, s) => [...s].forEach((ch, i) => out.setUint8(o + i, ch.charCodeAt(0)));
  str(0, 'RIFF');
  out.setUint32(4, 36 + pcm.byteLength, true);
  str(8, 'WAVEfmt ');
  out.setUint32(16, 16, true);
  out.setUint16(20, 1, true); // PCM
  out.setUint16(22, 1, true); // mono
  out.setUint32(24, rate, true);
  out.setUint32(28, rate * 2, true);
  out.setUint16(32, 2, true);
  out.setUint16(34, 16, true);
  str(36, 'data');
  out.setUint32(40, pcm.byteLength, true);
  new Int16Array(out.buffer, 44).set(pcm);
  return new Blob([out.buffer], { type: 'audio/wav' });
}

/** Play part of a decoded buffer, for previewing a clip before uploading. */
export function previewBuffer(buf, start, len) {
  const ac = audioCtx();
  const src = ac.createBufferSource();
  src.buffer = buf;
  const g = ac.createGain();
  g.gain.value = board.volume;
  src.connect(g).connect(ac.destination);
  src.start(0, start, len);
  return () => src.stop();
}
