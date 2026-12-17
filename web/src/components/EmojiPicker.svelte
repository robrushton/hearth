<script>
  // Small emoji picker: search, recently used (this device), categories.
  let { x, y, onPick, onClose } = $props();

  const CATEGORIES = [
    ['Smileys', [
      ['😀', 'grin smile happy'], ['😂', 'joy laugh tears lol'], ['🤣', 'rofl laugh'], ['😊', 'blush smile'],
      ['😍', 'heart eyes love'], ['😘', 'kiss'], ['😎', 'cool sunglasses'], ['🤔', 'thinking hmm'],
      ['😐', 'neutral meh'], ['🙄', 'eye roll'], ['😴', 'sleep tired'], ['😭', 'sob cry'],
      ['😢', 'sad cry tear'], ['😡', 'angry mad'], ['🤯', 'mind blown'], ['😱', 'scream shock'],
      ['🥳', 'party celebrate'], ['😅', 'sweat nervous'], ['😬', 'grimace awkward'], ['🙃', 'upside down'],
      ['🤡', 'clown'], ['💀', 'skull dead lol'], ['👀', 'eyes look'], ['🫡', 'salute'],
    ]],
    ['Gestures', [
      ['👍', 'thumbs up yes like +1'], ['👎', 'thumbs down no -1'], ['👏', 'clap'], ['🙌', 'raise hands hooray'],
      ['🙏', 'pray thanks please'], ['👋', 'wave hi bye'], ['🤝', 'handshake deal'], ['💪', 'muscle strong'],
      ['✌️', 'peace victory'], ['🤞', 'fingers crossed luck'], ['👌', 'ok perfect'], ['🫶', 'heart hands'],
    ]],
    ['Hearts', [
      ['❤️', 'heart love red'], ['🧡', 'orange heart'], ['💛', 'yellow heart'], ['💚', 'green heart'],
      ['💙', 'blue heart'], ['💜', 'purple heart'], ['🖤', 'black heart'], ['💔', 'broken heart'],
    ]],
    ['Things', [
      ['🔥', 'fire lit hot'], ['✨', 'sparkles'], ['⭐', 'star'], ['🎉', 'tada party'],
      ['💯', 'hundred 100'], ['✅', 'check yes done'], ['❌', 'x no cross'], ['❓', 'question'],
      ['❗', 'exclamation'], ['⚠️', 'warning'], ['🎮', 'game controller'], ['🏆', 'trophy win'],
      ['🍕', 'pizza'], ['☕', 'coffee'], ['🍿', 'popcorn'], ['🚀', 'rocket ship launch'],
      ['💡', 'idea bulb'], ['🐛', 'bug'], ['📌', 'pin'], ['🎵', 'music note'],
    ]],
  ];

  let query = $state('');
  let el;
  let input;
  let recent = $state(JSON.parse(localStorage.getItem('recentEmoji') || '[]'));

  const results = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q) return null;
    return CATEGORIES.flatMap(([, list]) => list).filter(([e, words]) => words.includes(q) || e === q);
  });

  let pos = $state({ left: 0, top: 0 });
  $effect(() => {
    const w = el?.offsetWidth ?? 320;
    const h = el?.offsetHeight ?? 360;
    pos = {
      left: Math.max(8, Math.min(x - w, innerWidth - w - 8)),
      top: Math.max(8, Math.min(y, innerHeight - h - 8)),
    };
    input?.focus();
  });

  function pick(e) {
    recent = [e, ...recent.filter((r) => r !== e)].slice(0, 16);
    localStorage.setItem('recentEmoji', JSON.stringify(recent));
    onPick(e);
  }

  function onKeydown(e) {
    if (e.key === 'Escape') onClose();
    if (e.key === 'Enter' && results?.length) pick(results[0][0]);
  }
</script>

<svelte:window onpointerdown={(e) => el && !el.contains(e.target) && onClose()} />

<div class="picker" bind:this={el} style:left="{pos.left}px" style:top="{pos.top}px" role="dialog" aria-label="Pick an emoji">
  <input bind:this={input} bind:value={query} placeholder="Search emoji" onkeydown={onKeydown} aria-label="Search emoji" />
  <div class="scroll">
    {#if results}
      {#if results.length}
        {@render grid(results.map(([e, w]) => [e, w]))}
      {:else}
        <p class="none">No emoji match "{query}"</p>
      {/if}
    {:else}
      {#if recent.length}
        <h4>Recent</h4>
        {@render grid(recent.map((e) => [e, '']))}
      {/if}
      {#each CATEGORIES as [name, list] (name)}
        <h4>{name}</h4>
        {@render grid(list)}
      {/each}
    {/if}
  </div>
</div>

{#snippet grid(list)}
  <div class="grid">
    {#each list as [e, words] (e)}
      <button class="emoji" title={words.split(' ')[0] || e} onclick={() => pick(e)}>{e}</button>
    {/each}
  </div>
{/snippet}

<style>
  .picker {
    position: fixed;
    z-index: 25;
    width: 320px;
    max-height: 360px;
    display: flex;
    flex-direction: column;
    background: var(--bg-1);
    border: 1px solid var(--bg-4);
    border-radius: 10px;
    box-shadow: 0 8px 30px rgb(0 0 0 / 0.5);
    overflow: hidden;
  }
  input { margin: 8px; padding: 8px; }
  .scroll { overflow-y: auto; padding: 0 8px 8px; }
  h4 {
    margin: 8px 4px 4px;
    font-size: 11px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-2);
  }
  .grid { display: grid; grid-template-columns: repeat(8, 1fr); }
  .emoji {
    background: none;
    font-size: 22px;
    line-height: 1;
    padding: 5px 0;
    border-radius: 6px;
  }
  .emoji:hover { background: var(--bg-3); }
  .none { color: var(--text-2); font-size: 13px; text-align: center; }
</style>
