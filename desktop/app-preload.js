// Preload for the main window. The window shows either the bundled connect page
// (a file: URL) or the Hearth web app from the server, so this exposes the
// bridge for whichever page is loaded. main.js also checks who is calling.
const { contextBridge, ipcRenderer } = require('electron');

if (location.protocol === 'file:') {
  contextBridge.exposeInMainWorld('hearthConnect', {
    state: () => ipcRenderer.invoke('connect:state'),
    connect: (address) => ipcRenderer.invoke('connect:go', address),
  });
} else {
  contextBridge.exposeInMainWorld('hearthDesktop', {
    changeServer: () => ipcRenderer.send('server:change'),
    // Global mute / deafen shortcuts: { mute, deafen } accelerators -> { registered, failed }
    setShortcuts: (combos) => ipcRenderer.invoke('shortcuts:set', combos),
    onShortcut: (cb) => {
      const listener = (_e, action) => cb(action);
      ipcRenderer.on('shortcut', listener);
      return () => ipcRenderer.removeListener('shortcut', listener);
    },
  });
}
