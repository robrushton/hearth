<script>
  import { avatars } from '../lib/avatars.svelte.js';

  // A person's profile picture, or the first letter of their name.
  let { name = '', cls = '', url = undefined } = $props();
  const pic = $derived(url !== undefined ? url : avatars[name]);
  const safe = $derived(typeof pic === 'string' && pic.startsWith('/uploads/') ? pic : '');
</script>

<span class="avatar {cls}" class:pic={safe} style:background-image={safe ? `url("${safe}")` : null} aria-hidden="true"
  >{safe ? '' : (name[0]?.toUpperCase() ?? '?')}</span>
