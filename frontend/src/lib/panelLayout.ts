// panelLayout.ts —— 面板构建器改版（第四包件一）的纯函数：两行标题中间省略、单位缩放、
// 24 列栅格的拖拽排版（碰撞下推＋向上压实）、新面板顺排补位。与后端 panelgen.AutoPlace 同口径。

export interface GridPos { x: number; y: number; w: number; h: number }

export const GRID_COLS = 24;

/** 中间省略：保留首尾，中间用 … 替换（第一行对象名只许中间省略）。 */
export function middleEllipsis(text: string, maxChars: number): string {
  const chars = Array.from(text);
  if (maxChars < 3 || chars.length <= maxChars) return text;
  const keep = maxChars - 1;
  const head = Math.ceil(keep / 2);
  const tail = keep - head;
  return chars.slice(0, head).join('') + '…' + (tail > 0 ? chars.slice(chars.length - tail).join('') : '');
}

function trimNum(v: number): string {
  const a = Math.abs(v);
  if (a >= 100) return v.toFixed(0);
  if (a >= 10) return v.toFixed(1);
  return v.toFixed(2);
}

function scale(v: number, base: number, units: string[]): string {
  let i = 0;
  let x = v;
  while (Math.abs(x) >= base && i < units.length - 1) {
    x /= base;
    i++;
  }
  return `${trimNum(x)} ${units[i]}`;
}

/** 按 Grafana unit id 出带单位的显示值（容量/速率自动缩放）。 */
export function formatValue(v: number, unit?: string): string {
  if (!Number.isFinite(v)) return '—';
  switch (unit) {
    case 'percent':
      return `${trimNum(v)}%`;
    case 'celsius':
      return `${trimNum(v)} °C`;
    case 'bytes':
      return scale(v, 1024, ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']);
    case 'kbytes':
      return scale(v, 1024, ['KiB', 'MiB', 'GiB', 'TiB', 'PiB']);
    case 'mbytes':
      return scale(v, 1024, ['MiB', 'GiB', 'TiB', 'PiB']);
    case 'bps':
      return scale(v, 1000, ['bps', 'Kbps', 'Mbps', 'Gbps', 'Tbps']);
    case 'Bps':
      return scale(v, 1000, ['B/s', 'KB/s', 'MB/s', 'GB/s', 'TB/s']);
    case 'Mbits':
      return scale(v, 1000, ['Mbps', 'Gbps', 'Tbps']);
    case 's': {
      const a = Math.abs(v);
      if (a >= 86400) return `${trimNum(v / 86400)} d`;
      if (a >= 3600) return `${trimNum(v / 3600)} h`;
      if (a >= 60) return `${trimNum(v / 60)} min`;
      return `${trimNum(v)} s`;
    }
    case 'ms':
      return `${trimNum(v)} ms`;
    case 'cps':
    case 'reqps':
      return `${scale(v, 1000, ['', 'K', 'M', 'G']).trim()}/s`;
    case 'dBm':
      return `${trimNum(v)} dBm`;
    case 'watt':
      return `${trimNum(v)} W`;
    case 'mwatt':
      return `${trimNum(v)} mW`;
    case 'volt':
      return `${trimNum(v)} V`;
    case 'mvolt':
      return `${trimNum(v)} mV`;
    case 'amp':
      return `${trimNum(v)} A`;
    case 'mamp':
      return `${trimNum(v)} mA`;
    case 'rotrpm':
      return `${trimNum(v)} rpm`;
    default:
      return scale(v, 1000, ['', 'K', 'M', 'B', 'T']).trim();
  }
}

export function collides(a: GridPos, b: GridPos): boolean {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}

export function clampPos(p: GridPos): GridPos {
  const w = Math.max(3, Math.min(GRID_COLS, Math.round(p.w)));
  const h = Math.max(4, Math.min(30, Math.round(p.h)));
  const x = Math.max(0, Math.min(GRID_COLS - w, Math.round(p.x)));
  const y = Math.max(0, Math.round(p.y));
  return { x, y, w, h };
}

/** 拖拽/改尺寸后的排版：被动面板与主动面板相撞即下推，最后整体向上压实（不留空洞）。 */
export function resolveLayout(items: GridPos[], active: number): GridPos[] {
  const out = items.map((p) => clampPos(p));
  // 1) 下推：按 y 顺序处理，凡与已定位面板相撞者推到其下方
  const order = out.map((_, i) => i).sort((a, b) => (a === active ? -1 : b === active ? 1 : out[a].y - out[b].y || out[a].x - out[b].x));
  const placed: number[] = [];
  for (const i of order) {
    let moved = true;
    while (moved) {
      moved = false;
      for (const j of placed) {
        if (collides(out[i], out[j])) {
          out[i] = { ...out[i], y: out[j].y + out[j].h };
          moved = true;
        }
      }
    }
    placed.push(i);
  }
  // 2) 压实：按 y 从上到下，每个面板尽量上移（主动面板不动，保证拖到哪就在哪）
  const byY = out.map((_, i) => i).sort((a, b) => out[a].y - out[b].y || out[a].x - out[b].x);
  for (const i of byY) {
    if (i === active) continue;
    while (out[i].y > 0) {
      const up = { ...out[i], y: out[i].y - 1 };
      if (out.some((o, j) => j !== i && collides(up, o))) break;
      out[i] = up;
    }
  }
  return out;
}

/** 新面板补位：从现有面板底部起逐行顺排（放不下换行，行高取最高者）。 */
export function appendPlace(existing: GridPos[], sizes: Array<{ w: number; h: number }>): GridPos[] {
  let y = existing.reduce((m, p) => Math.max(m, p.y + p.h), 0);
  let x = 0;
  let rowH = 0;
  return sizes.map((s) => {
    const w = Math.max(3, Math.min(GRID_COLS, s.w || 12));
    const h = Math.max(4, s.h || 8);
    if (x + w > GRID_COLS) {
      x = 0;
      y += rowH;
      rowH = 0;
    }
    const p = { x, y, w, h };
    x += w;
    rowH = Math.max(rowH, h);
    return p;
  });
}
