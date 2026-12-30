const API_BASE = 'http://127.0.0.1:8899';
const DEFAULT_BYPASS = ['localhost', '127.*', '10.*', '172.16.*', '192.168.*', '<local>'];

function parseHostPort(addr, fallbackPort) {
  const parts = String(addr || '').split(':');
  const host = parts[0] || '127.0.0.1';
  const port = parseInt(parts[1], 10) || fallbackPort;
  return { host, port };
}

async function fetchAppStatus() {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 1500);
  try {
    const res = await fetch(`${API_BASE}/api/status`, { signal: controller.signal });
    if (!res.ok) return null;
    return await res.json();
  } catch (e) {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

function setBadge(text, color) {
  chrome.action.setBadgeText({ text });
  chrome.action.setBadgeBackgroundColor({ color });
}

async function applyProxyMode(desiredMode, statusData) {
  const mode = desiredMode || 'off';
  if (mode === 'off') {
    await chrome.proxy.settings.set({ value: { mode: 'system' }, scope: 'regular' });
    setBadge('', '#475569');
    return { applied: 'off', online: !!statusData };
  }

  const status = statusData !== undefined ? statusData : await fetchAppStatus();
  // Auto-fail-safe: if MultiWAN desktop app is not running, revert to direct/system so browsing never breaks
  if (!status) {
    await chrome.proxy.settings.set({ value: { mode: 'system' }, scope: 'regular' });
    setBadge('OFF', '#ef4444');
    return { applied: 'failsafe', online: false };
  }

  const addr = mode === 'turbo'
    ? (status.turboProxy || '127.0.0.1:8889')
    : (status.httpProxy || '127.0.0.1:8888');
  const { host, port } = parseHostPort(addr, mode === 'turbo' ? 8889 : 8888);
  const bypassList = Array.isArray(status.bypassDomains) && status.bypassDomains.length > 0
    ? status.bypassDomains
    : DEFAULT_BYPASS;

  await chrome.proxy.settings.set({
    value: {
      mode: 'fixed_servers',
      rules: {
        singleProxy: { scheme: 'http', host, port },
        bypassList
      }
    },
    scope: 'regular'
  });

  if (mode === 'turbo') {
    setBadge('TB', '#16a34a');
  } else {
    setBadge('2W', '#0284c7');
  }
  return { applied: mode, online: true, bypassCount: bypassList.length };
}

async function syncFromStorage() {
  const { proxyMode = 'off' } = await chrome.storage.local.get(['proxyMode']);
  return applyProxyMode(proxyMode);
}

chrome.runtime.onInstalled.addListener(() => {
  chrome.alarms.create('multiwan-health', { periodInMinutes: 0.5 });
  syncFromStorage();
});

chrome.runtime.onStartup.addListener(() => {
  chrome.alarms.create('multiwan-health', { periodInMinutes: 0.5 });
  syncFromStorage();
});

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === 'multiwan-health') {
    syncFromStorage();
  }
});

chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  if (msg && msg.type === 'SET_MODE') {
    chrome.storage.local.set({ proxyMode: msg.mode }).then(async () => {
      const result = await applyProxyMode(msg.mode);
      sendResponse(result);
    });
    return true;
  }
  if (msg && msg.type === 'SYNC_NOW') {
    syncFromStorage().then(sendResponse);
    return true;
  }
});
