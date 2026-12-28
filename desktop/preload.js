// The few things the page may ask of the desktop. Everything else goes through Mailroom's own API.
const { contextBridge, ipcRenderer, webUtils } = require('electron');
contextBridge.exposeInMainWorld('desktop', {
  state: () => ipcRenderer.invoke('state'),
  set: change => ipcRenderer.invoke('set', change),
  pickFiles: () => ipcRenderer.invoke('pickFiles'),
  pickFolder: () => ipcRenderer.invoke('pickFolder'),
  mailFolder: () => ipcRenderer.invoke('mailFolder'),
  restore: () => ipcRenderer.invoke('restore'),
  pathOf: file => webUtils.getPathForFile(file),
  ready: () => ipcRenderer.send('ready'),
  badge: n => ipcRenderer.send('badge', n),
  onOpen: f => ipcRenderer.on('open', (_, what) => f(what)),
});
