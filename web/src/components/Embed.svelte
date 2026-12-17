<script>
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';

  // One inline embed under a message (see lib/embeds.js). Images, videos and
  // YouTube thumbnails load from the other site, which sees your IP address.
  let { embed, onOpen, onLoad } = $props();
  let failed = $state(false);
  let playing = $state(false);
  let frame = $state(null);
  let tweetHeight = $state(300);

  // X / Twitter's embed page tells its parent how tall the post is.
  onMount(() => {
    if (embed.type !== 'tweet') return;
    const onMessage = (e) => {
      if (e.origin !== 'https://platform.twitter.com' || e.source !== frame?.contentWindow) return;
      const msg = e.data?.['twttr.embed'];
      const h = msg?.method === 'twttr.private.resize' ? msg.params?.[0]?.height : null;
      if (typeof h === 'number' && h > 0) {
        tweetHeight = Math.min(Math.ceil(h), 900);
        onLoad?.();
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  });
</script>

{#if !failed}
  {#if embed.type === 'image'}
    <button class="embed img" onclick={() => onOpen?.(embed.url)} title="Open image">
      <img src={embed.url} alt="" loading="lazy" referrerpolicy="no-referrer" onload={onLoad} onerror={() => (failed = true)} />
    </button>
  {:else if embed.type === 'video'}
    <!-- svelte-ignore a11y_media_has_caption -->
    <video class="embed vid" src={embed.url} controls preload="metadata" onloadedmetadata={onLoad} onerror={() => (failed = true)}></video>
  {:else if embed.type === 'youtube'}
    <div class="embed yt">
      {#if playing}
        <iframe src="https://www.youtube-nocookie.com/embed/{embed.id}?autoplay=1&start={embed.start}" title="YouTube video"
          allow="autoplay; encrypted-media; picture-in-picture; fullscreen" allowfullscreen
          referrerpolicy="strict-origin-when-cross-origin"></iframe>
      {:else}
        <button class="thumb" onclick={() => (playing = true)} title="Play video here">
          <img src="https://i.ytimg.com/vi/{embed.id}/hqdefault.jpg" alt="" loading="lazy" referrerpolicy="no-referrer" onload={onLoad} />
          <span class="play"><Icon name="play" size={26} /></span>
        </button>
      {/if}
    </div>
  {:else if embed.type === 'tweet'}
    <iframe bind:this={frame} class="embed tweet" style:height="{tweetHeight}px" title="Post on X"
      src="https://platform.twitter.com/embed/Tweet.html?id={embed.id}&theme=dark&dnt=true"
      referrerpolicy="strict-origin-when-cross-origin" sandbox="allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox"></iframe>
  {/if}
{/if}

<style>
  .embed { display: block; margin: 4px 0; justify-self: start; border-radius: 8px; overflow: hidden; border: none; }
  .img { background: none; padding: 0; }
  .img img { display: block; max-width: min(420px, 100%); max-height: 320px; object-fit: contain; }
  .vid { max-width: min(480px, 100%); max-height: 360px; background: #000; }
  .yt { width: min(480px, 100%); aspect-ratio: 16 / 9; background: #000; }
  .yt iframe { width: 100%; height: 100%; border: 0; }
  .thumb { position: relative; width: 100%; height: 100%; padding: 0; background: #000; }
  .thumb img { width: 100%; height: 100%; object-fit: cover; display: block; }
  .play { position: absolute; inset: 0; margin: auto; width: 64px; height: 44px; border-radius: 12px; background: rgb(255 0 0 / 0.85); color: #fff; display: grid; place-items: center; }
  .thumb:hover .play { background: #f00; }
  .tweet { width: min(550px, 100%); background: transparent; color-scheme: normal; }
</style>
