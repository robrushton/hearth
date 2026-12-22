<script>
  import { dir } from '../lib/directory.svelte.js';

  // A person's profile picture, or the first letter of their name.
  let { id = '', name = undefined, cls = '', url = undefined } = $props();
  const pic = $derived(url !== undefined ? url : dir.users[id]?.avatar);
  const safe = $derived(typeof pic === 'string' && pic.startsWith('/uploads/') ? pic : '');
  const letter = $derived((dir.users[id]?.name ?? name ?? '')[0]?.toUpperCase() ?? '?');
</script>

<span class="avatar {cls}" class:pic={safe} style:background-image={safe ? `url("${safe}")` : null} aria-hidden="true"
  >{safe ? '' : letter}</span>
