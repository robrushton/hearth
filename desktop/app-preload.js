// Runs in the Hearth page loaded from the server. Exposes only "change server".
const { contextBridge, ipcRenderer } = require('electron');

contextBridge.exposeInMainWorld('hearthDesktop', {
  changeServer: () => ipcRenderer.send('server:change'),
});
