import { isVideo } from './embeds.js';

export function requestId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('');
}

// Owned by one signed-in account and one conversation, even while the
// corresponding Chat is unmounted. Never read the active view after an await.
export class Draft {
  text = $state('');
  pending = $state(null);
  replyingTo = $state(null);
  busy = $state(false);
  uploadPct = $state(null);
  error = $state('');
  controller = new AbortController();

  // Keep only attempted sends for reload recovery in this tab. Raw files
  // never go into storage. After upload, retry with the same protected URL.
  constructor(user, channel) {
    this.key = 'hearth:send:' + user + ':' + channel;
    let saved;
    try { saved = JSON.parse(sessionStorage.getItem(this.key)); } catch {}
    if (!saved) return;
    this.text = saved.text;
    this.replyingTo = saved.reply;
    this.attempt = saved.attempt;
    const url = saved.attempt?.imageUrl;
    if (url) this.pending = { url, preview: url, video: isVideo(url), size: saved.size, fileName: saved.fileName };
    this.error = saved.missingFile ? 'Upload interrupted. Attach the file again.' : 'Unconfirmed message. Check history or press Enter to retry.';
  }

  remember() {
    try {
      sessionStorage.setItem(this.key, JSON.stringify({
        text: this.text, reply: this.replyingTo && { id: this.replyingTo.id, authorId: this.replyingTo.authorId },
        attempt: this.attempt, fileName: this.pending?.fileName, size: this.pending?.size, missingFile: !!this.pending && !this.pending.url,
      }));
    } catch {} // storage may be disabled
  }

  forget() {
    try { sessionStorage.removeItem(this.key); } catch {}
  }

  clearPending() {
    this.attempt = null;
    this.forget();
    if (this.pending?.preview?.startsWith('blob:')) URL.revokeObjectURL(this.pending.preview);
    this.pending = null;
  }

  dispose() {
    this.controller.abort();
    this.clearPending();
  }
}
