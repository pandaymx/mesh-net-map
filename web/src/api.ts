import { EdgeState, NetcheckInfo, ProbeConfig, Snapshot, SpeedtestResult } from './types';

async function reqJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
    ...init,
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore
    }
    throw new Error(msg);
  }
  return res.json();
}

export const api = {
  getSnapshot: () => reqJSON<Snapshot>('/api/snapshot'),
  probeNow: () => reqJSON<{ ok: boolean }>('/api/probe/now', { method: 'POST' }),
  probeNode: (id: string) =>
    reqJSON<EdgeState>(`/api/probe/node/${encodeURIComponent(id)}`, { method: 'POST' }),
  runMeshSweep: (sourceIds: string[], confirmProd: boolean) =>
    reqJSON<{ ok: boolean; sources: number }>('/api/probe/mesh-sweep', {
      method: 'POST',
      body: JSON.stringify({ sourceIds, confirmProd }),
    }),
  runNetcheck: () => reqJSON<NetcheckInfo>('/api/netcheck', { method: 'POST' }),
  updateConfig: (patch: Partial<ProbeConfig>) =>
    reqJSON<ProbeConfig>('/api/config', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  startSpeedtest: (payload: {
    targetId?: string;
    targetName?: string;
    targetIP?: string;
    engine: string;
    direction: string;
    sizeMb: number;
    agentPort?: number;
    httpUrl?: string;
    confirmProd?: boolean;
  }) =>
    reqJSON<SpeedtestResult>('/api/speedtest/start', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  cancelSpeedtest: (id: string) =>
    reqJSON<{ cancelled: boolean }>(`/api/speedtest/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
    }),
  deleteSpeedtest: (id: string) =>
    reqJSON<{ deleted: boolean }>(`/api/speedtest/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
};

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 100 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

export function formatTime(ts?: number): string {
  if (!ts) return '--:--:--';
  return new Date(ts).toLocaleTimeString('zh-CN', { hour12: false });
}

export function rttColor(rttMs: number, mode?: string, lossPct = 0): string {
  if (mode === 'offline') return '#475569';
  if (lossPct >= 15 || rttMs > 120) return '#f43f5e';
  if (mode === 'derp') return '#a855f7';
  if (mode === 'estimated') return '#64748b';
  if (rttMs <= 0) return '#64748b';
  if (rttMs < 15) return '#10b981';
  if (rttMs < 50) return '#06b6d4';
  if (rttMs <= 120) return '#f59e0b';
  return '#f43f5e';
}

export function rttCellBg(rttMs: number, mode?: string): string {
  if (mode === 'offline') return 'rgba(30, 41, 59, 0.55)';
  if (mode === 'derp') return 'rgba(168, 85, 247, 0.24)';
  if (rttMs <= 0) return 'rgba(30, 41, 59, 0.4)';
  if (rttMs < 15) return 'rgba(16, 185, 129, 0.24)';
  if (rttMs < 50) return 'rgba(6, 182, 212, 0.22)';
  if (rttMs <= 120) return 'rgba(245, 158, 11, 0.24)';
  return 'rgba(244, 63, 94, 0.28)';
}
