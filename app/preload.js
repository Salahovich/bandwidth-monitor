const { contextBridge, ipcRenderer } = require('electron');

contextBridge.exposeInMainWorld('bm', {
  close: () => ipcRenderer.invoke('app:close'),
  minimize: () => ipcRenderer.invoke('app:minimize'),
  apiBase: () => ipcRenderer.invoke('app:api-base'),
  resize: (h) => ipcRenderer.invoke('app:resize', h),
});
