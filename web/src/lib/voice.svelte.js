// LiveKit is most of the app's code and only needed in voice, so it loads on
// first use (and is prefetched once the page is idle).
let lk = null; // the import, once started
let LK = null; // the module, once loaded
const loadLiveKit = () => (lk ??= import('livekit-client').then((m) => (LK = m)));
if (typeof window !== 'undefined') {
  (window.requestIdleCallback ?? ((f) => setTimeout(f, 3000)))(() => loadLiveKit().catch(() => {}));
}
import { nameOf } from './directory.svelte.js';
import { useAppPort } from './voice-route.js';
import { api } from './api.js';
import { sounds } from './sounds.js';
import { captureOptions } from './audio-settings.svelte.js';

/**
 * Wraps a LiveKit room as one drop-in/drop-out voice channel.
 * Reactive fields drive the UI; onJoin/onLeave tell the chat server
 * so everyone's sidebar shows who is in which channel.
 */
// Push to talk keeps sending for a moment after the key is let go, so the end
// of a word isn't cut off.
const RELEASE_DELAY = 20;

const ELSEWHERE = 'You joined voice on another device, so you left it here.';

export class Voice {
  channelId = $state(null);
  status = $state('idle'); // idle | connecting | connected
  muted = $state(false);
  deafened = $state(false);
  sharing = $state(false);
  camera = $state(false); // your webcam is on
  // Push to talk: the mic only sends while the key is held (talking).
  pushToTalk = $state(false);
  talking = $state(false);
  speaking = $state([]); // identities currently talking
  participants = $state.raw([]); // [{ identity, micOff, sharing, camera (video track or null), local }]
  screens = $state.raw([]); // [{ key, identity, track, local }]
  focused = $state(null); // identity whose screen is shown large, or null
  error = $state('');
  // How loud *you* hear each person: { [account id]: { voice, stream } }, 0..2.
  // Saved on your account per person, so it follows them to any channel.
  volumes = $state({});
  // What your roles let you send in voice (the server enforces it too).
  canSpeak = $state(true);
  canStream = $state(true);

  #room = null;
  #releaseTimer = 0;
  #audio = new Map(); // track sid -> <audio>
  #hooks;
  #saveTimers = new Map();
  #sharers = null; // who was screen sharing at the last refresh (null until joined)
  #lastStats = null;
  #forcedMute = false; // muted by setPerms, not by the user
  #popouts = new Map(); // identity -> { win, video, msg, mirror, track }

  constructor(hooks = {}) {
    this.#hooks = hooks;
  }

  /** Load the signed-in user's saved per-person volumes. */
  async loadVolumes() {
    try {
      this.volumes = await api.volumes();
    } catch (e) {
      console.warn('could not load volumes', e);
      this.volumes = {};
    }
    this.#applyVolumes();
  }

  volumeOf(id) {
    return { voice: 1, stream: 1, ...this.volumes[id] };
  }

  /** kind is 'voice' or 'stream'; value 0..2. Applies now, saves shortly after. */
  setVolume(id, kind, value) {
    const v = { ...this.volumeOf(id), [kind]: Math.max(0, Math.min(2, value)) };
    this.volumes[id] = v;
    this.#applyVolumes();
    clearTimeout(this.#saveTimers.get(id));
    this.#saveTimers.set(
      id,
      setTimeout(() => {
        this.#saveTimers.delete(id);
        api.putVolume(id, v).catch((e) => console.warn('save volume failed', e));
      }, 400),
    );
  }

  #applyVolumes() {
    const room = this.#room;
    if (!room) return;
    for (const p of room.remoteParticipants.values()) {
      const v = this.volumeOf(p.identity);
      p.setVolume(this.deafened ? 0 : v.voice, LK.Track.Source.Microphone);
      p.setVolume(this.deafened ? 0 : v.stream, LK.Track.Source.ScreenShareAudio);
    }
  }

  /** Apply new Speak / Stream permissions, e.g. after an admin changed your roles. */
  async setPerms({ speak, stream }) {
    this.canSpeak = speak;
    this.canStream = stream;
    if (!speak && !this.muted) {
      this.muted = true;
      this.#forcedMute = true; // unmute again when speaking is allowed (e.g. leaving the AFK channel)
      await this.#applyMic();
    } else if (speak && this.#forcedMute) {
      this.#forcedMute = false;
      this.muted = false;
      await this.#applyMic();
    }
    if (!stream && (this.sharing || this.camera)) {
      await this.#room?.localParticipant.setScreenShareEnabled(false).catch(() => {});
      await this.#room?.localParticipant.setCameraEnabled(false).catch(() => {});
      this.#refresh();
    }
  }

  /** Join a voice channel; `watch` is someone whose screen to open large. */
  async join(channelId, { watch = null } = {}) {
    if (this.channelId === channelId && this.status !== 'idle') {
      if (watch) this.focused = watch;
      return;
    }
    await this.leave();
    this.focused = watch;
    this.channelId = channelId;
    this.status = 'connecting';
    this.#sharers = null;
    this.#lastStats = null;
    this.error = '';
    try {
      await loadLiveKit();
    } catch (e) {
      lk = null; // let the next try fetch it again
      this.status = 'idle';
      this.channelId = null;
      this.error = `Couldn't load voice: ${e.message}`;
      return;
    }
    if (this.channelId !== channelId || this.status !== 'connecting') return; // joined elsewhere meanwhile
    const room = new LK.Room({
      dynacast: true,
      // play through Web Audio so per-person volume can go above 100%
      webAudioMix: true,
      audioCaptureDefaults: captureOptions(),
      // keep streams flowing to a popped-out window while this one is minimized
      adaptiveStream: { pauseVideoInBackground: false },
    });
    this.#room = room;
    if (import.meta.env.DEV) window.__hearthRoom = room; // debugging aid, dev server only
    this.#wire(room);
    try {
      const { token, url } = await api.voiceToken(channelId);
      if (this.#room !== room) return;
      if (!url) useAppPort();
      // With the server's bundled LiveKit, voice goes through the server's own
      // address (wss://<server>/livekit); otherwise the server names LiveKit's URL.
      const lkUrl = url || `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/livekit`;
      await room.connect(lkUrl, token);
    } catch (e) {
      if (this.#room !== room) return;
      this.error = `Could not connect to voice: ${e.message}`;
      await this.leave();
      return;
    }
    if (this.#room !== room) return; // left while connecting
    this.status = 'connected';
    sounds.personJoined(room.localParticipant.identity);
    this.#hooks.onJoin?.(channelId);
    if (!this.canSpeak && !this.muted) {
      this.muted = true;
      this.#forcedMute = true;
    }
    try {
      await room.startAudio();
      await this.#syncMic(room);
    } catch (e) {
      if (this.#room !== room) return;
      this.muted = true;
      this.error = `Microphone unavailable (${e.message}). You can still listen.`;
    }
    this.#refresh();
  }

  /** This account joined a call on another device; this one hangs up. */
  async leftElsewhere(channelId) {
    if (this.channelId !== channelId) return;
    await this.leave();
    this.error = ELSEWHERE;
  }

  async leave() {
    const room = this.#room;
    const wasIn = this.channelId !== null;
    clearTimeout(this.#releaseTimer);
    this.#room = null;
    if (room) await room.disconnect();
    for (const el of this.#audio.values()) el.remove();
    this.#audio.clear();
    this.#closePopouts();
    this.channelId = null;
    this.status = 'idle';
    this.sharing = false;
    this.camera = false;
    this.talking = false;
    this.focused = null;
    this.speaking = [];
    this.participants = [];
    this.screens = [];
    if (wasIn) {
      sounds.personLeft(room?.localParticipant.identity ?? '');
      this.#hooks.onLeave?.();
    }
  }

  // The mic sends unless muted or deafened, and with push to talk only while the key is held.
  #micOn() {
    return !this.muted && !this.deafened && (!this.pushToTalk || this.talking);
  }

  async setPushToTalk(on) {
    clearTimeout(this.#releaseTimer);
    this.pushToTalk = on;
    this.talking = false;
    await this.#applyMic();
  }

  /** Push-to-talk key went down (true) or up (false). */
  async setTalking(held) {
    if (!this.pushToTalk || (held && this.status !== 'connected')) return;
    clearTimeout(this.#releaseTimer);
    if (this.talking === held) return;
    if (!held) {
      this.#releaseTimer = setTimeout(() => {
        this.talking = false;
        this.#applyMic();
      }, RELEASE_DELAY);
      return;
    }
    this.talking = true;
    await this.#applyMic();
  }

  async toggleCamera() {
    const room = this.#room;
    if (!room) return;
    if (!this.camera && !this.canStream) {
      this.error = "You don't have permission to turn on your camera.";
      return;
    }
    try {
      await room.localParticipant.setCameraEnabled(!this.camera, { resolution: LK.VideoPresets.h720.resolution });
    } catch (e) {
      this.error = e.name === 'NotAllowedError' ? 'Camera access was blocked.' : `Camera unavailable: ${e.message}`;
    }
    this.#refresh();
  }

  /**
   * Connection quality for the info popup: ping (ms, round trip to the voice
   * server), inLoss (% of incoming voice packets lost since the last call),
   * outLoss (% of yours the server reports lost), jitter (ms). null = unknown.
   */
  async stats() {
    const room = this.#room;
    if (!room || this.status !== 'connected') return null;
    const tracks = [];
    const mic = room.localParticipant.getTrackPublication(LK.Track.Source.Microphone)?.track;
    if (mic) tracks.push(mic);
    for (const p of room.remoteParticipants.values()) {
      for (const pub of p.trackPublications.values()) if (pub.track?.kind === LK.Track.Kind.Audio) tracks.push(pub.track);
    }
    let ping = null, outLoss = null, jitter = null, lost = 0, recv = 0;
    for (const t of tracks) {
      const report = await t.getRTCStatsReport?.().catch(() => null);
      report?.forEach((s) => {
        if (s.type === 'candidate-pair' && s.nominated && s.currentRoundTripTime != null) ping = Math.max(ping ?? 0, s.currentRoundTripTime * 1000);
        if (s.type === 'inbound-rtp' && s.kind === 'audio') {
          lost += Math.max(0, s.packetsLost ?? 0);
          recv += s.packetsReceived ?? 0;
          if (s.jitter != null) jitter = Math.max(jitter ?? 0, s.jitter * 1000);
        }
        if (s.type === 'remote-inbound-rtp' && s.kind === 'audio' && s.fractionLost != null) outLoss = s.fractionLost * 100;
      });
    }
    if (ping === null && room.engine?.client?.rtt) ping = room.engine.client.rtt;
    const prev = this.#lastStats;
    this.#lastStats = { lost, recv };
    let inLoss = null;
    const dl = prev ? lost - prev.lost : lost, dr = prev ? recv - prev.recv : recv;
    if (dl >= 0 && dr >= 0 && dl + dr > 0) inLoss = (100 * dl) / (dl + dr);
    else if (dr === 0 && dl === 0 && recv > 0) inLoss = 0;
    return { ping, inLoss, outLoss, jitter };
  }

  async toggleMute() {
    this.#forcedMute = false;
    if (this.deafened) {
      // unmuting while deafened undeafens too
      await this.toggleDeafen();
      if (!this.muted) return;
    }
    if (this.muted && !this.canSpeak) {
      this.error = "You don't have permission to speak.";
      return;
    }
    this.muted = !this.muted;
    await this.#applyMic();
  }

  /** Use the current microphone settings (device, noise suppression…) in the live call. */
  async applyAudioSettings() {
    const room = this.#room;
    if (!room) return;
    room.options.audioCaptureDefaults = { ...room.options.audioCaptureDefaults, ...captureOptions() };
    const track = room.localParticipant.getTrackPublication(LK.Track.Source.Microphone)?.track;
    if (!track) return; // picked up the next time the mic turns on
    try {
      await track.restartTrack(captureOptions());
    } catch (e) {
      this.error = `Couldn't switch microphone settings: ${e.message}`;
    }
  }

  /**
   * Open someone's stream in a window of its own: resizable, movable to another
   * monitor, full screen with a double-click or F11. It keeps playing while this
   * window shows something else. Its sound still plays here, at your stream volume.
   */
  popOut(identity) {
    const open = this.#popouts.get(identity);
    if (open && !open.win.closed) return open.win.focus();
    let id = 0;
    for (const ch of identity) id = (id * 31 + ch.codePointAt(0)) >>> 0;
    const win = window.open('', `hearth-stream-${id}`, 'popup,width=1280,height=720');
    if (!win) {
      this.error = 'The pop-out window was blocked. Allow pop-ups for this site and try again.';
      return;
    }
    const doc = win.document;
    const icon = doc.createElement('link');
    icon.rel = 'icon';
    icon.href = new URL('/favicon.svg', location.href).href;
    const style = doc.createElement('style');
    style.textContent = `html, body { margin: 0; height: 100%; background: #000; overflow: hidden; }
      video { width: 100%; height: 100%; object-fit: contain; display: block; }
      .msg { position: fixed; inset: 0; display: grid; place-items: center; color: #aaa; font: 15px system-ui, sans-serif; }
      .hint { position: fixed; top: 10px; left: 50%; transform: translateX(-50%); padding: 6px 12px; border-radius: 6px;
        background: rgb(0 0 0 / 0.6); color: #ddd; font: 12px system-ui, sans-serif; transition: opacity 0.4s; pointer-events: none; }`;
    doc.head.replaceChildren(icon, style);
    doc.title = `${nameOf(identity)}'s stream · Hearth`;
    const video = doc.createElement('video');
    video.autoplay = video.muted = video.playsInline = true;
    const msg = doc.createElement('div');
    msg.className = 'msg';
    msg.hidden = true;
    const hint = doc.createElement('div');
    hint.className = 'hint';
    hint.textContent = 'Double-click or F11 for full screen';
    setTimeout(() => (hint.style.opacity = '0'), 2500);
    doc.body.replaceChildren(video, msg, hint);
    const toggleFull = () => (doc.fullscreenElement ? doc.exitFullscreen() : doc.documentElement.requestFullscreen()).catch(() => {});
    video.addEventListener('dblclick', toggleFull);
    win.addEventListener('keydown', (e) => {
      if (e.key === 'F11' || e.key === 'f') {
        e.preventDefault();
        toggleFull();
      }
    });
    // LiveKit sends video at the size it's shown here, and pauses it when it
    // isn't shown at all. The popup is another document it can't see, so an
    // invisible stand-in the popup's size stays attached on this page.
    const mirror = document.createElement('video');
    mirror.muted = true;
    mirror.setAttribute('aria-hidden', 'true');
    Object.assign(mirror.style, { position: 'fixed', left: '0', top: '0', opacity: '0', pointerEvents: 'none', zIndex: '-1' });
    const size = () => Object.assign(mirror.style, { width: `${win.innerWidth}px`, height: `${win.innerHeight}px` });
    size();
    win.addEventListener('resize', size);
    document.body.append(mirror);
    const entry = { win, video, msg, mirror, track: null };
    this.#popouts.set(identity, entry);
    win.addEventListener('pagehide', () => this.#closePopout(identity, entry));
    this.#syncPopouts();
  }

  /** Whose streams are popped out right now. */
  isPoppedOut(identity) {
    const p = this.#popouts.get(identity);
    return !!p && !p.win.closed;
  }

  #syncPopouts() {
    for (const [identity, p] of this.#popouts) {
      if (p.win.closed) {
        this.#closePopout(identity, p);
        continue;
      }
      const track = this.screens.find((s) => s.identity === identity)?.track ?? null;
      if (track === p.track) continue;
      p.track?.detach(p.mirror);
      p.track = track;
      if (track) {
        track.attach(p.mirror);
        p.video.srcObject = new MediaStream([track.mediaStreamTrack]);
        p.msg.hidden = true;
      } else {
        p.video.srcObject = null;
        p.msg.textContent = `${nameOf(identity)} isn't streaming right now.`;
        p.msg.hidden = false;
      }
    }
  }

  #closePopout(identity, p) {
    if (this.#popouts.get(identity) !== p) return;
    this.#popouts.delete(identity);
    p.track?.detach(p.mirror);
    p.mirror.remove();
    if (!p.win.closed) p.win.close();
  }

  #closePopouts() {
    for (const [identity, p] of [...this.#popouts]) this.#closePopout(identity, p);
  }

  async toggleDeafen() {
    this.deafened = !this.deafened;
    // With webAudioMix the <audio> elements are kept muted by LiveKit and sound
    // goes through per-track gain nodes, so deafen = volume 0 on everyone.
    this.#applyVolumes();
    await this.#applyMic();
  }

  async toggleScreenShare() {
    const room = this.#room;
    if (!room) return;
    if (!this.sharing && !this.canStream) {
      this.error = "You don't have permission to share your screen.";
      return;
    }
    try {
      await room.localParticipant.setScreenShareEnabled(
        !this.sharing,
        {
          audio: true,
          systemAudio: 'include',
          selfBrowserSurface: 'exclude',
          resolution: LK.ScreenSharePresets.h1080fps30.resolution,
          contentHint: 'detail',
        },
        { screenShareEncoding: LK.ScreenSharePresets.h1080fps30.encoding },
      );
    } catch (e) {
      // NotAllowedError = user cancelled the picker; not worth surfacing
      if (e.name !== 'NotAllowedError') this.error = `Screen share failed: ${e.message}`;
    }
    this.#refresh();
  }

  #openingMic = null;

  async #publishMic(room, opening) {
    // Acquire the input before asking LiveKit for a sender. Reserving a
    // sender for an absent device can leave subsequent unmute attempts silent.
    const participant = room.localParticipant;
    const [track] = await participant.createTracks({ audio: captureOptions(), video: false });
    if (room !== this.#room || !this.#micOn() || this.status !== 'connected') {
      track.stop();
      return;
    }
    opening.track = track;
    try {
      await participant.publishTrack(track, { source: LK.Track.Source.Microphone });
    } catch (error) {
      track.stop();
      throw error;
    }
  }

  async #syncMic(room) {
    // A release can arrive while LiveKit is still creating the track.
    while (this.#room === room) {
      const enabled = this.#micOn();
      let opening = this.#openingMic;
      if (opening?.room === room) {
        if (!enabled && opening.track) await opening.track.mute();
        await opening.done;
        continue;
      }
      if (enabled && !room.localParticipant.getTrackPublication(LK.Track.Source.Microphone)?.track) {
        opening = { room };
        this.#openingMic = opening;
        opening.done = this.#publishMic(room, opening);
        try {
          await opening.done;
        } finally {
          if (this.#openingMic === opening) this.#openingMic = null;
        }
      } else {
        await room.localParticipant.setMicrophoneEnabled(enabled);
      }
      if (enabled === this.#micOn()) return;
    }
  }

  async #applyMic() {
    const room = this.#room;
    if (!room || (this.status !== 'connected' && this.#micOn())) return;
    try {
      await this.#syncMic(room);
    } catch (e) {
      if (this.#room !== room) return;
      this.muted = true;
      this.error = `Microphone unavailable: ${e.message}`;
    }
    this.#refresh();
  }

  #wire(room) {
    const refresh = () => this.#refresh();
    room
      .on(LK.RoomEvent.TrackSubscribed, (track) => {
        if (track.kind === LK.Track.Kind.Audio) {
          const el = track.attach();
          el.dataset.hearthAudio = '';
          document.body.appendChild(el);
          this.#audio.set(track.sid, el);
          this.#applyVolumes();
        }
        refresh();
      })
      .on(LK.RoomEvent.TrackUnsubscribed, (track, pub) => {
        track.detach().forEach((el) => el.remove());
        for (const sid of [track.sid, pub?.trackSid]) {
          this.#audio.get(sid)?.remove();
          this.#audio.delete(sid);
        }
        refresh();
      })
      .on(LK.RoomEvent.ActiveSpeakersChanged, (speakers) => {
        this.speaking = speakers.map((p) => p.identity);
      })
      .on(LK.RoomEvent.ParticipantConnected, (p) => sounds.personJoined(p.identity))
      .on(LK.RoomEvent.ParticipantDisconnected, (p) => sounds.personLeft(p.identity))
      .on(LK.RoomEvent.Disconnected, (reason) => {
        if (this.#room !== room) return;
        this.leave();
        if (reason === LK.DisconnectReason.DUPLICATE_IDENTITY) this.error = ELSEWHERE;
      })
      .on(LK.RoomEvent.Reconnecting, () => {
        if (this.#room !== room) return;
        this.status = 'connecting';
        clearTimeout(this.#releaseTimer);
        this.talking = false;
        if (this.pushToTalk) this.#applyMic();
      })
      .on(LK.RoomEvent.Reconnected, () => {
        if (this.#room !== room) return;
        this.status = 'connected';
        this.#applyMic();
      });
    for (const ev of [
      LK.RoomEvent.ParticipantConnected,
      LK.RoomEvent.ParticipantDisconnected,
      LK.RoomEvent.TrackMuted,
      LK.RoomEvent.TrackUnmuted,
      LK.RoomEvent.TrackPublished,
      LK.RoomEvent.TrackUnpublished,
      LK.RoomEvent.LocalTrackPublished,
      LK.RoomEvent.LocalTrackUnpublished,
    ]) {
      room.on(ev, refresh);
    }
  }

  #refresh() {
    const room = this.#room;
    if (!room) return;
    const all = [room.localParticipant, ...room.remoteParticipants.values()];
    const cameraOf = (p) => {
      const pub = p.getTrackPublication(LK.Track.Source.Camera);
      return pub?.track && !pub.isMuted ? pub.track : null;
    };
    this.participants = all.map((p) => ({
      identity: p.identity,
      micOff: !p.isMicrophoneEnabled,
      sharing: p.isScreenShareEnabled,
      camera: cameraOf(p),
      local: p === room.localParticipant,
    }));
    this.camera = room.localParticipant.isCameraEnabled;
    // Stream start / end sounds for anyone in the call (not for streams already running when you join).
    const sharers = new Set(all.filter((p) => p.isScreenShareEnabled).map((p) => p.identity));
    if (this.#sharers) {
      if ([...sharers].some((n) => !this.#sharers.has(n))) sounds.streamStart();
      else if ([...this.#sharers].some((n) => !sharers.has(n))) sounds.streamEnd();
    }
    this.#sharers = sharers;
    const screens = [];
    for (const p of all) {
      const pub = p.getTrackPublication(LK.Track.Source.ScreenShare);
      if (pub?.track) {
        screens.push({
          key: `${p.identity}:${pub.trackSid}`,
          identity: p.identity,
          track: pub.track,
          local: p === room.localParticipant,
        });
      }
    }
    this.screens = screens;
    this.#syncPopouts();
    const sharing = room.localParticipant.isScreenShareEnabled;
    if (sharing !== this.sharing) {
      this.sharing = sharing;
      // tell the chat server so people outside the call see the LIVE badge
      this.#hooks.onShare?.(sharing);
    }
  }
}

/** Svelte action: render a LiveKit video track in a <video> element. */
export function attachTrack(node, track) {
  track.attach(node);
  return {
    update(next) {
      track.detach(node);
      track = next;
      track.attach(node);
    },
    destroy() {
      track.detach(node);
    },
  };
}
