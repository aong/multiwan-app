const API_BASE = 'http://127.0.0.1:8899';

function fmtSpeed(bps) {
  if (bps >= 1024 * 1024) return (bps / (1024 * 1024)).toFixed(2) + ' MB/s';
  if (bps >= 1024) return (bps / 1024).toFixed(1) + ' KB/s';
  return Math.round(bps) + ' B/s';
}

function updateActiveButton(mode) {
  document.getElementById('btnOff').className = 'mode-btn' + (mode === 'off' ? ' active' : '');
  document.getElementById('btnSmart').className = 'mode-btn' + (mode === 'smart' ? ' active' : '');
  document.getElementById('btnTurbo').className = 'mode-btn' + (mode === 'turbo' ? ' active-turbo' : '');
}

async function refreshUI() {
  const { proxyMode = 'off' } = await chrome.storage.local.get(['proxyMode']);
  updateActiveButton(proxyMode);

  const pill = document.getElementById('statusPill');
  const warn = document.getElementById('offlineWarn');
  try {
    const res = await fetch(`${API_BASE}/api/status`);
    if (!res.ok) throw new Error('offline');
    const data = await res.json();
    pill.textContent = 'App Online';
    pill.className = 'status-pill online';
    warn.style.display = 'none';

    let rx = 0, tx = 0, healthy = 0, enabled = 0;
    for (const iface of data.interfaces || []) {
      rx += iface.rxBps || 0;
      tx += iface.txBps || 0;
      if (iface.enabled) {
        enabled++;
        if (iface.healthy) healthy++;
      }
    }
    document.getElementById('rxVal').textContent = fmtSpeed(rx);
    document.getElementById('txVal').textContent = fmtSpeed(tx);
    document.getElementById('wanVal').textContent = `${healthy} / ${enabled}`;
    document.getElementById('bypassVal').textContent = `${(data.bypassDomains || []).length} domains`;
  } catch (e) {
    pill.textContent = 'App Offline';
    pill.className = 'status-pill offline';
    warn.style.display = proxyMode !== 'off' ? 'block' : 'none';
  }
}

document.querySelectorAll('.mode-btn').forEach(btn => {
  btn.addEventListener('click', async () => {
    const mode = btn.dataset.mode;
    updateActiveButton(mode);
    await chrome.runtime.sendMessage({ type: 'SET_MODE', mode });
    await refreshUI();
  });
});

document.getElementById('openAppBtn').addEventListener('click', async () => {
  try {
    await fetch(`${API_BASE}/api/window/show`, { method: 'POST' });
    window.close();
  } catch (e) {}
});

chrome.runtime.sendMessage({ type: 'SYNC_NOW' }).catch(() => {});
refreshUI();
setInterval(refreshUI, 1000);
