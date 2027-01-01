async function req(method, url, body) {
  const opts = { method, headers: {} };
  if (body instanceof FormData) {
    opts.body = body;
  } else if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(url, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error(data.error || `${res.status} ${res.statusText}`);
    err.status = res.status;
    throw err;
  }
  return data;
}

export const api = {
  me: () => req('GET', '/api/me'),
  checkInvite: (code) => req('POST', '/api/auth/invite', { code }),
  register: (username, password, code, displayName) =>
    req('POST', '/api/auth/register', { username, password, code, displayName }),
  invites: () => req('GET', '/api/invites'),
  createInvite: (expiresInHours, maxUses) => req('POST', '/api/invites', { expiresInHours, maxUses }),
  revokeInvite: (code) => req('DELETE', `/api/invites/${encodeURIComponent(code)}`),
  login: (username, password) => req('POST', '/api/auth/login', { username, password }),
  logout: () => req('POST', '/api/auth/logout'),
  rename: (name) => req('PUT', '/api/me/name', { name }),
  renameServer: (name) => req('PUT', '/api/server/name', { name }),
  roles: () => req('GET', '/api/roles'),
  createRole: (role) => req('POST', '/api/roles', role),
  updateRole: (id, changes) => req('PATCH', `/api/roles/${id}`, changes),
  deleteRole: (id) => req('DELETE', `/api/roles/${id}`),
  users: () => req('GET', '/api/users'),
  setUserRole: (id, roleId, on) =>
    req(on ? 'PUT' : 'DELETE', `/api/users/${id}/roles/${roleId}`),
  setChannelAccess: (id, isPrivate, roles) => req('PUT', `/api/channels/${id}/access`, { private: isPrivate, roles }),
  channels: () => req('GET', '/api/channels'),
  changePassword: (current, password) => req('PUT', '/api/me/password', { current, password }),
  makeRecoveryCode: (current) => req('POST', '/api/me/recovery-code', { current }), // { code }, shown once
  makePasswordReset: (id) => req('POST', `/api/users/${id}/password-reset`),
  resetPassword: (code, password) => req('POST', '/api/auth/reset', { code, password }),
  kick: (id) => req('DELETE', `/api/users/${id}`),
  serverMute: (id, muted) => req('PUT', `/api/users/${id}/server-mute`, { muted }),
  moveMember: (id, channelId) => req('POST', `/api/users/${id}/move`, { channelId }),
  health: () => req('GET', '/api/admin/health'),
  backupNow: () => req('POST', '/api/admin/backups'),
  installUpdate: () => req('POST', '/api/admin/update'), // { version }; the server restarts
  setNotify: (prefs) => req('PUT', '/api/me/notify', prefs), // { channelId (0 = server), muted?, level? }
  markRead: (channelId, messageId) => req('PUT', `/api/channels/${channelId}/read`, { messageId }),
  openDM: (user) => req('POST', '/api/dms', { user }),
  createChannel: (name, kind, categoryId = 0) => req('POST', '/api/channels', { name, kind, categoryId }),
  categories: () => req('GET', '/api/categories'),
  createCategory: (name) => req('POST', '/api/categories', { name }),
  renameCategory: (id, name) => req('PATCH', `/api/categories/${id}`, { name }),
  deleteCategory: (id) => req('DELETE', `/api/categories/${id}`),
  setLayout: (layout) => req('PUT', '/api/layout', layout),
  message: (id) => req('GET', `/api/messages/${id}`),
  startThread: (messageId, name) => req('POST', `/api/messages/${messageId}/thread`, { name }),
  renameThread: (id, name) => req('PATCH', `/api/channels/${id}/thread`, { name }),
  sounds: () => req('GET', '/api/sounds'),
  uploadSound: (file, name, emoji, millis) => {
    const fd = new FormData();
    fd.append('file', file, 'sound');
    fd.append('name', name);
    fd.append('emoji', emoji);
    fd.append('millis', String(millis));
    return req('POST', '/api/sounds', fd);
  },
  deleteSound: (id) => req('DELETE', `/api/sounds/${id}`),
  playSound: (id) => req('POST', `/api/sounds/${id}/play`),
  setMySounds: (join, leave) => req('PUT', '/api/me/sounds', { join, leave }),
  setAFK: (channelId, minutes) => req('PUT', '/api/server/afk', { channelId, minutes }),
  deleteChannel: (id) => req('DELETE', `/api/channels/${id}`),
  messages: (channelId, before) =>
    req('GET', `/api/channels/${channelId}/messages?limit=50${before ? `&before=${before}` : ''}`),
  pins: (channelId) => req('GET', `/api/channels/${channelId}/pins`),
  search: (q, channelId) =>
    req('GET', `/api/search?${new URLSearchParams(channelId ? { q, channel: channelId } : { q })}`),
  config: () => req('GET', '/api/config'),
  setAvatar: (file) => {
    const fd = new FormData();
    fd.append('file', file);
    return req('POST', '/api/me/avatar', fd);
  },
  clearAvatar: () => req('DELETE', '/api/me/avatar'),
  // Attachment for a message; onProgress(0..1) while it uploads.
  upload: (file, onProgress, signal) =>
    new Promise((resolve, reject) => {
      const fd = new FormData();
      fd.append('file', file);
      const xhr = new XMLHttpRequest();
      xhr.open('POST', '/api/upload');
      xhr.upload.onprogress = (e) => e.lengthComputable && onProgress?.(e.loaded / e.total);
      xhr.onload = () => {
        let data = {};
        try {
          data = JSON.parse(xhr.responseText);
        } catch {}
        if (xhr.status >= 200 && xhr.status < 300) resolve(data);
        else reject(new Error(data.error || `${xhr.status} ${xhr.statusText}`));
      };
      xhr.timeout = 15 * 60 * 1000;
      xhr.ontimeout = () => reject(new Error('Upload timed out. Check your connection and retry.'));
      xhr.onerror = () => reject(new Error('Upload failed; check your connection.'));
      xhr.onabort = () => reject(new Error('Upload canceled.'));
      const cancel = () => xhr.abort();
      signal?.addEventListener('abort', cancel, { once: true });
      xhr.onloadend = () => signal?.removeEventListener('abort', cancel);
      xhr.send(fd);
    }),
  voiceToken: (channelId) => req('POST', '/api/voice/token', { channelId }),
  volumes: () => req('GET', '/api/me/volumes'),
  putVolume: (target, v) => req('PUT', `/api/me/volumes/${encodeURIComponent(target)}`, v),
};

/**
 * Opens the chat WebSocket and keeps it open, reconnecting with backoff.
 * Returns { send, request, close }.
 */
export function connectSocket({ onEvent, onOpen, onClose }) {
  let ws;
  let closed = false;
  let delay = 500;
  let timer;
  const pending = new Map();
  function failPending() {
    for (const finish of pending.values()) finish({ error: 'Connection lost. Check the conversation or retry.' });
  }

  function open() {
    const proto = location.protocol === 'https:' ? 'wss' : 'ws';
    ws = new WebSocket(`${proto}://${location.host}/ws`);
    ws.onopen = () => {
      delay = 500;
      onOpen?.();
    };
    ws.onmessage = (e) => {
      if (closed) return;
      try {
        const event = JSON.parse(e.data);
        if (event.requestId) pending.get(event.requestId)?.(event);
        else onEvent(event);
      } catch (err) {
        console.error('bad event', err);
      }
    };
    ws.onclose = () => {
      failPending();
      if (!closed) onClose?.();
      if (closed) return;
      timer = setTimeout(open, delay);
      delay = Math.min(delay * 2, 8000);
    };
  }
  open();

  return {
    send(msg) {
      if (!closed && ws?.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify(msg));
        return true;
      }
      return false;
    },
    request(msg) {
      return new Promise((resolve, reject) => {
        const finish = ({ error, message }) => {
          clearTimeout(timeout);
          pending.delete(msg.requestId);
          if (error) reject(new Error(error));
          else resolve(message);
        };
        const timeout = setTimeout(() => finish({ error: 'Save unconfirmed. Check the conversation or retry.' }), 15000);
        pending.set(msg.requestId, finish);
        if (!this.send(msg)) finish({ error: 'Not connected. Retry when online.' });
      });
    },
    close() {
      closed = true;
      failPending();
      clearTimeout(timer);
      ws?.close();
    },
  };
}
