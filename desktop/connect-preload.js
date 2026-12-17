const { contextBridge, ipcRenderer } = require('electron');

contextBridge.exposeInMainWorld('hearthConnect', {
  state: () => ipcRenderer.invoke('connect:state'),
  connect: (address) => ipcRenderer.invoke('connect:go', address),
});
