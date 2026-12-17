<script>
  // Hearth's flame mark. Same drawing as public/favicon.svg.
  let { size = 24 } = $props();
  const id = Math.random().toString(36).slice(2, 8); // gradient ids must be unique per page
</script>

<svg width={size} height={size} viewBox="0 0 32 32" aria-hidden="true">
  <defs>
    <linearGradient id="o{id}" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#ffb347" />
      <stop offset="0.55" stop-color="#ff7a1a" />
      <stop offset="1" stop-color="#e8421c" />
    </linearGradient>
    <linearGradient id="i{id}" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#fff3b0" />
      <stop offset="1" stop-color="#ffc233" />
    </linearGradient>
  </defs>
  <path fill="url(#o{id})"
    d="M16.5 2c1.2 4.6 4.6 7 6.8 10.2 1.6 2.3 2.7 4.8 2.7 7.6C26 25.4 21.6 30 16 30S6 25.4 6 19.8c0-3.4 1.6-6.3 3.9-8.4-.1 2.5.8 4.4 2.6 5.3-.9-5.6 1.5-11 4-14.7z" />
  <path fill="url(#i{id})"
    d="M16.3 14.5c.6 2.6 2.6 3.9 3.6 5.6.6 1 .9 2 .9 3.1 0 2.9-2.2 5.1-4.8 5.1s-4.8-2.2-4.8-5.1c0-1.8.9-3.3 2.2-4.3.1 1.2.7 2.1 1.6 2.4-.5-2.6.2-4.8 1.3-6.8z" />
</svg>

<style>
  svg { display: block; flex: none; filter: drop-shadow(0 0 6px rgb(255 122 26 / 0.35)); }
</style>
