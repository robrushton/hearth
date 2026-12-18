// Microphone settings, saved in this browser (or desktop app profile): which
// input to use and the browser's voice processing. Noise suppression, echo
// cancellation and automatic gain are the WebRTC ones built into Chromium.

const STORE = 'hearth.audio';

export const audio = $state({
  deviceId: '', // '' = the system default
  noiseSuppression: true,
  echoCancellation: true,
  autoGainControl: true,
});
try {
  Object.assign(audio, JSON.parse(localStorage.getItem(STORE) || '{}'));
} catch {}

export function saveAudio() {
  localStorage.setItem(STORE, JSON.stringify(audio));
}

/** getUserMedia / LiveKit capture options for the mic. */
export function captureOptions() {
  return {
    deviceId: audio.deviceId || undefined,
    noiseSuppression: audio.noiseSuppression,
    echoCancellation: audio.echoCancellation,
    autoGainControl: audio.autoGainControl,
  };
}

/** Audio inputs, labelled once mic permission has been given. */
export async function microphones() {
  const all = await navigator.mediaDevices.enumerateDevices();
  return all.filter((d) => d.kind === 'audioinput' && d.deviceId !== 'communications');
}
