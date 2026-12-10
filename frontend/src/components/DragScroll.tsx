import * as React from 'react';

// DragScroll —— 全站宽表拖动横滑。
// 口径：底部横向滚动条够不着等于没有——表格容器内按住鼠标左键左右拖动即横向
// 滚动。行为定版：
// - 仅鼠标（触屏/触控板走原生横滑，不干预 pointerType!=mouse）。
// - 仅内容真溢出（scrollWidth>clientWidth）时启用，不溢出零干预。
// - 方向锁：横向位移先过阈值（5px）且大于纵向位移才进入拖动态；阈值内仍是
//   点击（行内按钮/复选框/链接不被吞）；纵向占优则整段手势让行给页面滚动。
// - 拖动结束后抑制紧随的一次 click（一拍），防拖完误触行内控件。
// - 拖动态光标 grabbing、容器内文本选择抑制，松开恢复。
const DRAG_THRESHOLD_PX = 5;

export function useDragScroll<T extends HTMLElement>() {
  const ref = React.useRef<T | null>(null);

  React.useEffect(() => {
    const el = ref.current;
    if (!el) return;

    let down = false;
    let dragging = false;
    let startX = 0;
    let startY = 0;
    let startScrollLeft = 0;

    const onPointerDown = (e: PointerEvent) => {
      if (e.pointerType !== 'mouse' || e.button !== 0) return;
      if (el.scrollWidth <= el.clientWidth) return;
      down = true;
      dragging = false;
      startX = e.clientX;
      startY = e.clientY;
      startScrollLeft = el.scrollLeft;
    };

    const onPointerMove = (e: PointerEvent) => {
      if (!down) return;
      const dx = e.clientX - startX;
      const dy = e.clientY - startY;
      if (!dragging) {
        if (Math.abs(dx) < DRAG_THRESHOLD_PX) return;
        if (Math.abs(dy) > Math.abs(dx)) {
          down = false; // 纵向占优：让行页面滚动，整段手势不再接管
          return;
        }
        dragging = true;
        el.style.cursor = 'grabbing';
        el.style.userSelect = 'none';
      }
      el.scrollLeft = startScrollLeft - dx;
      e.preventDefault();
    };

    const endDrag = () => {
      if (!down) return;
      down = false;
      if (!dragging) return;
      dragging = false;
      el.style.cursor = '';
      el.style.userSelect = '';
      const suppress = (ev: Event) => {
        ev.stopPropagation();
        ev.preventDefault();
      };
      el.addEventListener('click', suppress, { capture: true, once: true });
      window.setTimeout(() => el.removeEventListener('click', suppress, { capture: true }), 400);
    };

    el.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('pointermove', onPointerMove, { passive: false });
    window.addEventListener('pointerup', endDrag);
    window.addEventListener('pointercancel', endDrag);
    return () => {
      el.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', endDrag);
      window.removeEventListener('pointercancel', endDrag);
    };
  }, []);

  return ref;
}

// DragScrollDiv —— 给手写宽表容器（原 overflow-x-auto div）直接换用的封装，
// className 与子内容原样透传，只多拖动横滑行为。
export function DragScrollDiv({ children, ...props }: React.ComponentProps<'div'>) {
  const ref = useDragScroll<HTMLDivElement>();
  return (
    <div ref={ref} {...props}>
      {children}
    </div>
  );
}
