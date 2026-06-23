const { app, BrowserWindow, ipcMain, Menu } = require('electron');
const { spawn } = require('child_process');
const path = require('path');
const fs = require('fs');

const API_BASE = 'http://127.0.0.1:8765';

let mainWindow = null;
let backendProc = null;

function resolveBackendPath() {
  // Packaged: bundled into resources/. Dev: built into ../backend/.
  const candidates = [
    path.join(process.resourcesPath || '', 'backend', 'bandwidth-monitor.exe'),
    path.join(__dirname, '..', 'backend', 'bandwidth-monitor.exe'),
  ];
  for (const c of candidates) {
    if (c && fs.existsSync(c)) return c;
  }
  return null;
}

async function backendAlive() {
  try {
    const ctrl = new AbortController();
    const t = setTimeout(() => ctrl.abort(), 800);
    const res = await fetch(`${API_BASE}/api/health`, { signal: ctrl.signal });
    clearTimeout(t);
    return res.ok;
  } catch {
    return false;
  }
}

async function startBackend() {
  if (await backendAlive()) {
    console.log('backend already running (probably the autostart instance); not spawning');
    return;
  }
  const exe = resolveBackendPath();
  if (!exe) {
    console.error('backend binary not found; build it with `go build` in ../backend');
    return;
  }
  console.log('spawning backend:', exe);
  backendProc = spawn(exe, [], {
    cwd: path.dirname(exe),
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  });
  backendProc.stdout.on('data', d => process.stdout.write(`[backend] ${d}`));
  backendProc.stderr.on('data', d => process.stderr.write(`[backend] ${d}`));
  backendProc.on('exit', (code, sig) => {
    console.log(`backend exited code=${code} sig=${sig}`);
    backendProc = null;
  });
}

function stopBackend() {
  if (backendProc) {
    backendProc.kill();
    backendProc = null;
  }
}

function createWindow() {
  mainWindow = new BrowserWindow({
    width: 360,
    height: 200,
    resizable: false,
    useContentSize: true,
    frame: false,
    alwaysOnTop: true,
    skipTaskbar: false,
    transparent: false,
    backgroundColor: '#0f1117',
    webPreferences: {
      preload: path.join(__dirname, 'preload.js'),
      contextIsolation: true,
      nodeIntegration: false,
    },
  });
  mainWindow.setMenu(null);
  mainWindow.loadFile('index.html');
  // Uncomment for dev:
  // mainWindow.webContents.openDevTools({ mode: 'detach' });
  mainWindow.on('closed', () => { mainWindow = null; });
}

ipcMain.handle('app:close', () => { if (mainWindow) mainWindow.close(); });
ipcMain.handle('app:minimize', () => { if (mainWindow) mainWindow.minimize(); });
ipcMain.handle('app:api-base', () => API_BASE);
ipcMain.handle('app:resize', (_e, h) => {
  if (!mainWindow) return;
  const [w] = mainWindow.getContentSize();
  const newH = Math.max(120, Math.min(700, Math.floor(h)));
  mainWindow.setContentSize(w, newH, false);
});

app.whenReady().then(async () => {
  await startBackend();
  createWindow();
  app.on('activate', () => {
    if (BrowserWindow.getAllWindows().length === 0) createWindow();
  });
});

app.on('window-all-closed', () => {
  stopBackend();
  if (process.platform !== 'darwin') app.quit();
});

app.on('before-quit', stopBackend);
