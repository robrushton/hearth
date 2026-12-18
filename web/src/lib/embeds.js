// Finds links in a message that can be shown inline: direct image and video
// files, YouTube videos and X / Twitter posts. At most 4 per message.

const IMAGE = /\.(png|jpe?g|gif|webp|avif)$/i;
const VIDEO = /\.(mp4|webm|mov|m4v)$/i;

/** An uploaded attachment that's a video (uploads are saved as .mp4 or .webm). */
export const isVideo = (url) => /\.(mp4|webm)$/i.test(url ?? '');

function youtube(u) {
  const host = u.hostname.replace(/^(www\.|m\.|music\.)/, '');
  let id = '';
  if (host === 'youtu.be') id = u.pathname.slice(1).split('/')[0];
  else if (host === 'youtube.com' || host === 'youtube-nocookie.com') {
    if (u.pathname === '/watch') id = u.searchParams.get('v') ?? '';
    else {
      const m = u.pathname.match(/^\/(shorts|embed|live|v)\/([^/]+)/);
      if (m) id = m[2];
    }
  }
  if (!/^[\w-]{11}$/.test(id)) return null;
  // ?t=90, ?t=1m30s or &start=90
  const t = u.searchParams.get('t') ?? u.searchParams.get('start') ?? '';
  const parts = t.match(/^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s?)?$/);
  const start = parts ? (+parts[1] || 0) * 3600 + (+parts[2] || 0) * 60 + (+parts[3] || 0) : 0;
  return { type: 'youtube', id, start };
}

function tweet(u) {
  const host = u.hostname.replace(/^(www\.|mobile\.)/, '');
  if (!['twitter.com', 'x.com', 'fxtwitter.com', 'vxtwitter.com', 'fixupx.com'].includes(host)) return null;
  const m = u.pathname.match(/^\/[^/]+\/status(?:es)?\/(\d{5,25})/);
  return m ? { type: 'tweet', id: m[1] } : null;
}

export function embedsFor(text) {
  const out = [];
  const seen = new Set();
  for (const [raw] of (text ?? '').matchAll(/https?:\/\/[^\s<]+/g)) {
    const url = raw.replace(/[).,!?]+$/, '');
    if (seen.has(url)) continue;
    seen.add(url);
    let u;
    try {
      u = new URL(url);
    } catch {
      continue;
    }
    const e = IMAGE.test(u.pathname) ? { type: 'image' } : VIDEO.test(u.pathname) ? { type: 'video' } : youtube(u) ?? tweet(u);
    if (e) out.push({ ...e, url });
    if (out.length === 4) break;
  }
  return out;
}
