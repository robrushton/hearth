import { Room, RoomEvent, Track, ScreenSharePresets } from 'livekit-client';
import { api } from './api.js';

/**
 * Wraps a LiveKit room as one drop-in/drop-out voice channel.
 * Reactive fields drive the UI; onJoin/onLeave tell the chat server
 * so everyone's sidebar shows who is in which channel.
 */
export class Voice {
  channelId = $state(null);
  status = $state('idle'); // idle | connecting | connected
  muted = $state(false);
  deafened = $state(false);
  sharing = $state(false);
  speaking = $state([]); // identities currently talking
  participants = $state([]); // [{ identity, micOff, local }]
  screens = $state.raw([]); // [{ key, identity, track, local }]
  focused = $state(null); // identity whose screen is shown large, or null
  error = $state('');
  // How loud *you* hear each person: { [name]: { voice, stream } }, 0..2.
  // Saved on your account per person, so it follows them to any channel.
  volumes = $state({});
  // What your roles let you send in voice (the server enforces it too).
  canSpeak = $state(true);
  canStream = $state(true);

  #room = null;
  #audio = new Map(); // track sid -> <audio>
  #hooks;
  #saveTimers = new Map();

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

  volumeOf(name) {
    return { voice: 1, stream: 1, ...this.volumes[name] };
  }

  /** kind is 'voice' or 'stream'; value 0..2. Applies now, saves shortly after. */
  setVolume(name, kind, value) {
    const v = { ...this.volumeOf(name), [kind]: Math.max(0, Math.min(2, value)) };
    this.volumes[name] = v;
    this.#applyVolumes();
    clearTimeout(this.#saveTimers.get(name));
    this.#saveTimers.set(
      name,
      setTimeout(() => {
        this.#saveTimers.delete(name);
        api.putVolume(name, v).catch((e) => console.warn('save volume failed', e));
      }, 400),
    );
  }

  #applyVolumes() {
    const room = this.#room;
    if (!room) return;
    for (const p of room.remoteParticipants.values()) {
      const v = this.volumeOf(p.identity);
      p.setVolume(this.deafened ? 0 : v.voice, Track.Source.Microphone);
      p.setVolume(this.deafened ? 0 : v.stream, Track.Source.ScreenShareAudio);
    }
  }

  /** Apply new Speak / Stream permissions, e.g. after an admin changed your roles. */
  async setPerms({ speak, stream }) {
    this.canSpeak = speak;
    this.canStream = stream;
    if (!speak && !this.muted) {
      this.muted = true;
      await this.#applyMic();
    }
    if (!stream && this.sharing) {
      await this.#room?.localParticipant.setScreenShareEnabled(false).catch(() => {});
      this.#refresh();
    }
  }

  /** Move a connected call over to a new identity (after renaming yourself). */
  async rejoin() {
    if (this.channelId === null) return;
    const { channelId, focused } = this;
    await this.leave();
    await this.join(channelId, { watch: focused });
  }

  /** Join a voice channel; `watch` names someone whose screen to open large. */
  async join(channelId, { watch = null } = {}) {
    if (this.channelId === channelId && this.status !== 'idle') {
      if (watch) this.focused = watch;
      return;
    }
    await this.leave();
    this.focused = watch;
    this.channelId = channelId;
    this.status = 'connecting';
    this.error = '';
    const room = new Room({
      adaptiveStream: true,
      dynacast: true,
      // play through Web Audio so per-person volume can go above 100%
      webAudioMix: true,
      audioCaptureDefaults: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
    });
    this.#room = room;
    if (import.meta.env.DEV) window.__hearthRoom = room; // debugging aid, dev server only
    this.#wire(room);
    try {
      const { token, url } = await api.voiceToken(channelId);
      // With the server's bundled LiveKit, voice goes through the server's own
      // address (wss://<server>/livekit); otherwise the server names LiveKit's URL.
      const lkUrl = url || `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/livekit`;
      await room.connect(lkUrl, token);
    } catch (e) {
      this.error = `Could not connect to voice: ${e.message}`;
      await this.leave();
      return;
    }
    if (this.#room !== room) return; // left while connecting
    this.status = 'connected';
    this.#hooks.onJoin?.(channelId);
    if (!this.canSpeak) this.muted = true;
    try {
      await room.startAudio();
      await room.localParticipant.setMicrophoneEnabled(!this.muted && !this.deafened);
    } catch (e) {
      this.muted = true;
      this.error = `Microphone unavailable (${e.message}). You can still listen.`;
    }
    this.#refresh();
  }

  async leave() {
    const room = this.#room;
    const wasIn = this.channelId !== null;
    this.#room = null;
    if (room) await room.disconnect();
    for (const el of this.#audio.values()) el.remove();
    this.#audio.clear();
    this.channelId = null;
    this.status = 'idle';
    this.sharing = false;
    this.focused = null;
    this.speaking = [];
    this.participants = [];
    this.screens = [];
    if (wasIn) this.#hooks.onLeave?.();
  }

  async toggleMute() {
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
          resolution: ScreenSharePresets.h1080fps30.resolution,
          contentHint: 'detail',
        },
        { screenShareEncoding: ScreenSharePresets.h1080fps30.encoding },
      );
    } catch (e) {
      // NotAllowedError = user cancelled the picker; not worth surfacing
      if (e.name !== 'NotAllowedError') this.error = `Screen share failed: ${e.message}`;
    }
    this.#refresh();
  }

  async #applyMic() {
    const room = this.#room;
    if (!room || this.status !== 'connected') return;
    try {
      await room.localParticipant.setMicrophoneEnabled(!this.muted && !this.deafened);
    } catch (e) {
      this.error = `Microphone unavailable: ${e.message}`;
    }
    this.#refresh();
  }

  #wire(room) {
    const refresh = () => this.#refresh();
    room
      .on(RoomEvent.TrackSubscribed, (track) => {
        if (track.kind === Track.Kind.Audio) {
          const el = track.attach();
          el.dataset.hearthAudio = '';
          document.body.appendChild(el);
          this.#audio.set(track.sid, el);
          this.#applyVolumes();
        }
        refresh();
      })
      .on(RoomEvent.TrackUnsubscribed, (track, pub) => {
        track.detach().forEach((el) => el.remove());
        for (const sid of [track.sid, pub?.trackSid]) {
          this.#audio.get(sid)?.remove();
          this.#audio.delete(sid);
        }
        refresh();
      })
      .on(RoomEvent.ActiveSpeakersChanged, (speakers) => {
        this.speaking = speakers.map((p) => p.identity);
      })
      .on(RoomEvent.Disconnected, () => {
        if (this.#room === room) this.leave();
      })
      .on(RoomEvent.Reconnecting, () => (this.status = 'connecting'))
      .on(RoomEvent.Reconnected, () => (this.status = 'connected'));
    for (const ev of [
      RoomEvent.ParticipantConnected,
      RoomEvent.ParticipantDisconnected,
      RoomEvent.TrackMuted,
      RoomEvent.TrackUnmuted,
      RoomEvent.TrackPublished,
      RoomEvent.TrackUnpublished,
      RoomEvent.LocalTrackPublished,
      RoomEvent.LocalTrackUnpublished,
    ]) {
      room.on(ev, refresh);
    }
  }

  #refresh() {
    const room = this.#room;
    if (!room) return;
    const all = [room.localParticipant, ...room.remoteParticipants.values()];
    this.participants = all.map((p) => ({
      identity: p.identity,
      micOff: !p.isMicrophoneEnabled,
      sharing: p.isScreenShareEnabled,
      local: p === room.localParticipant,
    }));
    const screens = [];
    for (const p of all) {
      const pub = p.getTrackPublication(Track.Source.ScreenShare);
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
