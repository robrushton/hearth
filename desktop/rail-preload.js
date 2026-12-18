// Preload for the server rail (shell.html).
const { contextBridge, ipcRenderer } = require('electron');

contextBridge.exposeInMainWorld('hearthRail', {
  state: () => ipcRenderer.invoke('rail:state'),
  onUpdate: (cb) => ipcRenderer.on('rail:update', (_e, s) => cb(s)),
  select: (origin) => ipcRenderer.send('rail:select', origin),
  add: () => ipcRenderer.send('rail:add'),
  menu: (origin) => ipcRenderer.send('rail:menu', origin),
});
