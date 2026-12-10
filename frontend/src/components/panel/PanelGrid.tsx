// PanelGrid —— 预览区 24 列栅格（第四包件一·6，用户亲定拖拽排版）：拖标题栏换位、拖右下角改宽高；
// 松手后按碰撞下推＋向上压实重排，gridPos 回写面板定义（保存并原样下发 Grafana）。行高与 Grafana
// 一个栅格单位等高（30px），预览与下发长得一样。
import { useEffect, useRef, useState, type PointerEvent as RPointerEvent, type ReactNode } from 'react';
import { GripVertical } from 'lucide-react';
import { GRID_COLS, clampPos, type GridPos } from '@/lib/panelLayout';

export const ROW_PX = 30;
const GAP = 8;

interface DragState {
  index: number;
  mode: 'move' | 'resize';
  startX: number;
  startY: number;
  orig: GridPos;
}

export function PanelGrid({
  positions,
  onCommit,
  renderItem,
  dragHint,
}: {
  positions: GridPos[];
  onCommit: (index: number, pos: GridPos) => void;
  renderItem: (index: number, handle: ReactNode) => ReactNode;
  dragHint?: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(960);
  const [drag, setDrag] = useState<DragState | null>(null);
  const [ghost, setGhost] = useState<GridPos | null>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver((es) => setWidth(es[0].contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const colPx = (width + GAP) / GRID_COLS;
  const toPx = (p: GridPos) => ({
    left: p.x * colPx,
    top: p.y * (ROW_PX + GAP),
    width: p.w * colPx - GAP,
    height: p.h * (ROW_PX + GAP) - GAP,
  });

  const begin = (e: RPointerEvent, index: number, mode: DragState['mode']) => {
    e.preventDefault();
    (e.target as Element).setPointerCapture?.(e.pointerId);
    setDrag({ index, mode, startX: e.clientX, startY: e.clientY, orig: positions[index] });
    setGhost(positions[index]);
  };

  const onMove = (e: RPointerEvent) => {
    if (!drag) return;
    const dx = Math.round((e.clientX - drag.startX) / colPx);
    const dy = Math.round((e.clientY - drag.startY) / (ROW_PX + GAP));
    const o = drag.orig;
    setGhost(clampPos(drag.mode === 'move' ? { ...o, x: o.x + dx, y: o.y + dy } : { ...o, w: o.w + dx, h: o.h + dy }));
  };

  const end = () => {
    if (drag && ghost) onCommit(drag.index, ghost);
    setDrag(null);
    setGhost(null);
  };

  const bottom = positions.reduce((m, p) => Math.max(m, p.y + p.h), 0);
  const ghostBottom = ghost ? ghost.y + ghost.h : 0;
  const heightPx = Math.max(bottom, ghostBottom) * (ROW_PX + GAP);

  return (
    <div
      ref={ref}
      className="relative w-full select-none"
      style={{ height: heightPx }}
      onPointerMove={onMove}
      onPointerUp={end}
      onPointerCancel={end}
    >
      {ghost && (
        <div className="pointer-events-none absolute rounded-xl border-2 border-dashed border-primary/60 bg-primary/5" style={toPx(ghost)} />
      )}
      {positions.map((p, i) => {
        const box = drag?.index === i && ghost ? toPx(ghost) : toPx(p);
        const handle = (
          <span
            className="flex cursor-grab items-center text-muted-foreground active:cursor-grabbing"
            onPointerDown={(e) => begin(e, i, 'move')}
            title={dragHint}
            aria-label={dragHint}
          >
            <GripVertical className="size-3.5" />
          </span>
        );
        return (
          <div
            key={i}
            className={`absolute flex flex-col overflow-hidden rounded-xl border border-border bg-card shadow-[var(--shadow-soft)] ${drag?.index === i ? 'z-10 opacity-90' : ''}`}
            style={box}
          >
            {renderItem(i, handle)}
            <span
              className="absolute right-0 bottom-0 size-3.5 cursor-se-resize"
              style={{ background: 'linear-gradient(135deg, transparent 50%, var(--border) 50%)' }}
              onPointerDown={(e) => begin(e, i, 'resize')}
              aria-label={dragHint}
            />
          </div>
        );
      })}
    </div>
  );
}
