// Voice through the app's own port, for networks that block LiveKit's ports.
//
// The bundled LiveKit offers routes ("ICE candidates") on its own media ports.
// The server also takes media over TCP on the port this page came from
// (backend/voice_port.go), so for each TCP route LiveKit offers, offer that one
// too, with a lower priority: it's used only if nothing better connects.

let on = false;

/** The extra routes for one candidate line, or [] if it isn't a TCP one. */
export function appPortRoutes(line, { hostname, port, protocol }) {
  const f = line.split(' ');
  // candidate:<foundation> <component> tcp <priority> <ip> <port> typ host tcptype passive
  if (f.length < 8 || f[2].toLowerCase() !== 'tcp' || !/ tcptype passive/.test(line)) return [];
  const appPort = port || (protocol === 'https:' ? '443' : '80');
  const isIPv4 = /^\d+(\.\d+){3}$/.test(hostname);
  const hosts = new Set([f[4], ...(isIPv4 ? [hostname] : [])]);
  return [...hosts]
    .filter((h) => h !== f[4] || appPort !== f[5])
    .map((h, i) => {
      const g = [...f];
      g[0] += `9${i}`;
      g[3] = String(Math.max(1, Number(f[3]) - 1000 - i));
      g[4] = h;
      g[5] = appPort;
      return g.join(' ');
    });
}

/** A session description with the extra routes added after LiveKit's own. */
export function withAppPort(sdp, where) {
  const seen = new Set();
  return sdp
    .split('\r\n')
    .flatMap((l) => {
      if (l.startsWith('m=')) seen.clear();
      if (!l.startsWith('a=candidate:')) return [l];
      const extra = appPortRoutes(l.slice(2), where).filter((r) => {
        const f = r.split(' ');
        const key = `${f[1]} ${f[4]}`; // component and address
        return !seen.has(key) && seen.add(key);
      });
      return [l, ...extra.map((r) => `a=${r}`)];
    })
    .join('\r\n');
}

/** Offer the app's port as well, from now on. */
export function useAppPort() {
  if (on || !window.RTCPeerConnection) return;
  on = true;
  const add = RTCPeerConnection.prototype.addIceCandidate;
  RTCPeerConnection.prototype.addIceCandidate = function (c, ...rest) {
    if (c?.candidate) {
      for (const candidate of appPortRoutes(c.candidate, location)) {
        add.call(this, { candidate, sdpMid: c.sdpMid, sdpMLineIndex: c.sdpMLineIndex, usernameFragment: c.usernameFragment }).catch(() => {});
      }
    }
    return add.call(this, c, ...rest);
  };
  // LiveKit lists the routes it has so far in the description too.
  const set = RTCPeerConnection.prototype.setRemoteDescription;
  RTCPeerConnection.prototype.setRemoteDescription = function (d, ...rest) {
    return set.call(this, d?.sdp ? { type: d.type, sdp: withAppPort(d.sdp, location) } : d, ...rest);
  };
}
