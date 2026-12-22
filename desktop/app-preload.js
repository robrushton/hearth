// Preload for the pages beside the server rail. A page is either the bundled
// "add a server" page (a file: URL) or a Hearth server's web app, so this
// exposes the bridge for whichever is loaded. main.js also checks who is calling.
const { contextBridge, ipcRenderer } = require('electron');

const listen = (channel, cb) => {
  const listener = (_e, value) => cb(value);
  ipcRenderer.on(channel, listener);
  return () => ipcRenderer.removeListener(channel, listener);
};

if (location.protocol === 'file:') {
  contextBridge.exposeInMainWorld('hearthConnect', {
    state: () => ipcRenderer.invoke('connect:state'),
    connect: (address) => ipcRenderer.invoke('connect:go', address),
    cancel: () => ipcRenderer.send('connect:cancel'),
  });
} else {
  contextBridge.exposeInMainWorld('hearthDesktop', {
    changeServer: () => ipcRenderer.send('server:change'),
    // { name, inVoice }: shown in the server rail
    setInfo: (info) => ipcRenderer.send('server:info', info),
    // Keybinds are shared by every server: { binds, global: { registered, failed, hook } }
    getKeybinds: () => ipcRenderer.invoke('keybinds:get'),
    setKeybinds: (binds) => ipcRenderer.invoke('keybinds:set', binds),
    onKeybinds: (cb) => listen('keybinds', cb),
    onShortcut: (cb) => listen('shortcut', cb), // 'mute' | 'deafen' from the global keybinds
    pushToTalk: (held) => ipcRenderer.send('ptt:press', !!held), // from a page that isn't in voice
    onPushToTalk: (cb) => listen('ptt', cb), // true / false: pressed in another program or on another server's page
    onLeaveVoice: (cb) => listen('voice:leave', cb), // you joined voice on another server
    notify: (n) => ipcRenderer.send('server:notify', n), // you were @mentioned
    onOpenChannel: (cb) => listen('open-channel', cb), // a mention notification was clicked
  });
}
