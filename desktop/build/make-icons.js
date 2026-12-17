// Draws the Hearth flame (from web/public/favicon.svg) into the desktop app's
// icons, with no dependencies: build/icon.png (512px) and build/icon.ico
// (16–256px, for the Windows window, taskbar and installer).
//
//   node build/make-icons.js
//
// It understands just what the logo uses: <linearGradient> (vertical, in the
// shape's bounding box) and <path> with M/L/H/V/C/S/Z commands.

const fs = require('fs');
const path = require('path');
const zlib = require('zlib');

const svgFile = path.join(__dirname, '..', '..', 'web', 'public', 'favicon.svg');
const svg = fs.readFileSync(svgFile, 'utf8');
const VIEW = 32; // viewBox="0 0 32 32"

// ---- read gradients and paths ----
const gradients = {};
for (const m of svg.matchAll(/<linearGradient id="([^"]+)"[^>]*>([\s\S]*?)<\/linearGradient>/g)) {
  gradients[m[1]] = [...m[2].matchAll(/offset="([\d.]+)" stop-color="#([0-9a-f]{6})"/gi)].map((s) => ({
    at: Number(s[1]),
    rgb: [0, 2, 4].map((i) => parseInt(s[2].slice(i, i + 2), 16)),
  }));
}
const shapes = [...svg.matchAll(/<path fill="url\(#([^)]+)\)" d="([^"]+)"/g)].map((m) => ({
  stops: gradients[m[1]],
  poly: flatten(m[2]),
}));
if (!shapes.length) throw new Error('no paths found in ' + svgFile);

// Path data -> list of closed polygons (curves split into short lines).
function flatten(d) {
  const toks = d.match(/[a-zA-Z]|-?(?:\d+\.?\d*|\.\d+)(?:e-?\d+)?/g);
  const polys = [];
  let poly = [];
  let x = 0, y = 0, sx = 0, sy = 0, lastC = null, cmd = null, i = 0;
  const num = () => Number(toks[i++]);
  const cubic = (x1, y1, x2, y2, ex, ey) => {
    for (let k = 1; k <= 24; k++) {
      const t = k / 24, u = 1 - t;
      poly.push([
        u * u * u * x + 3 * u * u * t * x1 + 3 * u * t * t * x2 + t * t * t * ex,
        u * u * u * y + 3 * u * u * t * y1 + 3 * u * t * t * y2 + t * t * t * ey,
      ]);
    }
    lastC = [x2, y2];
    x = ex;
    y = ey;
  };
  while (i < toks.length) {
    if (/[a-zA-Z]/.test(toks[i])) cmd = toks[i++];
    const rel = cmd === cmd.toLowerCase();
    const ox = rel ? x : 0, oy = rel ? y : 0;
    switch (cmd.toUpperCase()) {
      case 'M':
        if (poly.length) polys.push(poly);
        x = ox + num(); y = oy + num();
        sx = x; sy = y;
        poly = [[x, y]];
        cmd = rel ? 'l' : 'L'; // further pairs are lines
        lastC = null;
        break;
      case 'L': x = ox + num(); y = oy + num(); poly.push([x, y]); lastC = null; break;
      case 'H': x = ox + num(); poly.push([x, y]); lastC = null; break;
      case 'V': y = oy + num(); poly.push([x, y]); lastC = null; break;
      case 'C': {
        const a = [ox + num(), oy + num(), ox + num(), oy + num(), ox + num(), oy + num()];
        cubic(...a);
        break;
      }
      case 'S': {
        const [x1, y1] = lastC ? [2 * x - lastC[0], 2 * y - lastC[1]] : [x, y];
        const a = [ox + num(), oy + num(), ox + num(), oy + num()];
        cubic(x1, y1, ...a);
        break;
      }
      case 'Z':
        x = sx; y = sy;
        polys.push(poly);
        poly = [];
        lastC = null;
        break;
      default:
        throw new Error('unsupported path command ' + cmd);
    }
  }
  if (poly.length) polys.push(poly);
  return polys;
}

// ---- rasterize ----
function render(size) {
  const SS = 4; // 4x4 samples per pixel for smooth edges
  const px = new Float32Array(size * size * 4); // premultiplied RGBA, 0..1
  const scale = size / VIEW;
  for (const { stops, poly } of shapes) {
    let minY = Infinity, maxY = -Infinity;
    for (const p of poly) for (const [, y] of p) { minY = Math.min(minY, y); maxY = Math.max(maxY, y); }
    const cover = new Float32Array(size * size);
    for (let row = 0; row < size * SS; row++) {
      const yy = (row + 0.5) / SS / scale;
      const xs = [];
      for (const p of poly) {
        for (let k = 0; k < p.length; k++) {
          const [x1, y1] = p[k], [x2, y2] = p[(k + 1) % p.length];
          if ((y1 <= yy) !== (y2 <= yy)) xs.push(x1 + ((yy - y1) / (y2 - y1)) * (x2 - x1));
        }
      }
      xs.sort((a, b) => a - b);
      const py = Math.floor(row / SS);
      for (let k = 0; k + 1 < xs.length; k += 2) {
        for (let col = Math.ceil(xs[k] * scale * SS - 0.5); col < xs[k + 1] * scale * SS - 0.5; col++) {
          if (col >= 0 && col < size * SS) cover[py * size + Math.floor(col / SS)] += 1 / (SS * SS);
        }
      }
    }
    for (let py = 0; py < size; py++) {
      const t = Math.min(1, Math.max(0, ((py + 0.5) / scale - minY) / (maxY - minY)));
      const rgb = gradientAt(stops, t);
      for (let pxx = 0; pxx < size; pxx++) {
        const a = Math.min(1, cover[py * size + pxx]);
        if (!a) continue;
        const o = (py * size + pxx) * 4;
        for (let c = 0; c < 3; c++) px[o + c] = (rgb[c] / 255) * a + px[o + c] * (1 - a);
        px[o + 3] = a + px[o + 3] * (1 - a);
      }
    }
  }
  const out = Buffer.alloc(size * size * 4);
  for (let k = 0; k < size * size; k++) {
    const a = px[k * 4 + 3];
    for (let c = 0; c < 3; c++) out[k * 4 + c] = a ? Math.round((px[k * 4 + c] / a) * 255) : 0;
    out[k * 4 + 3] = Math.round(a * 255);
  }
  return out;
}

function gradientAt(stops, t) {
  for (let k = 1; k < stops.length; k++) {
    if (t <= stops[k].at) {
      const a = stops[k - 1], b = stops[k];
      const f = (t - a.at) / (b.at - a.at || 1);
      return a.rgb.map((v, c) => v + (b.rgb[c] - v) * f);
    }
  }
  return stops[stops.length - 1].rgb;
}

// ---- encode ----
const CRC = new Int32Array(256).map((_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c;
});
function crc32(buf) {
  let c = -1;
  for (const b of buf) c = CRC[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ -1) >>> 0;
}
function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(type), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(body));
  return Buffer.concat([len, body, crc]);
}
function png(size) {
  const rgba = render(size);
  const raw = Buffer.alloc(size * (size * 4 + 1));
  for (let y = 0; y < size; y++) rgba.copy(raw, y * (size * 4 + 1) + 1, y * size * 4, (y + 1) * size * 4);
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(size, 0);
  ihdr.writeUInt32BE(size, 4);
  ihdr.set([8, 6, 0, 0, 0], 8); // 8-bit RGBA
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', ihdr),
    chunk('IDAT', zlib.deflateSync(raw, { level: 9 })),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}
function ico(sizes) {
  const images = sizes.map(png);
  const head = Buffer.alloc(6 + 16 * sizes.length);
  head.writeUInt16LE(0, 0);
  head.writeUInt16LE(1, 2); // icon
  head.writeUInt16LE(sizes.length, 4);
  let offset = head.length;
  sizes.forEach((s, k) => {
    const e = 6 + 16 * k;
    head[e] = s >= 256 ? 0 : s; // 0 means 256
    head[e + 1] = s >= 256 ? 0 : s;
    head.writeUInt16LE(1, e + 4); // planes
    head.writeUInt16LE(32, e + 6); // bits per pixel
    head.writeUInt32LE(images[k].length, e + 8);
    head.writeUInt32LE(offset, e + 12);
    offset += images[k].length;
  });
  return Buffer.concat([head, ...images]);
}

fs.writeFileSync(path.join(__dirname, 'icon.png'), png(512));
fs.writeFileSync(path.join(__dirname, 'icon.ico'), ico([16, 24, 32, 48, 64, 128, 256]));
console.log('wrote build/icon.png (512px) and build/icon.ico (16–256px)');
