// 全平台一套状态语义色与画布中性色（G6 画布 JS 侧消费；CSS 侧同名令牌在 styles.css）。
// 正常=绿 / 警告=黄 / 异常=红 / 未知=灰 / 置灰深灰 —— 未知一律灰，绝不用绿。
export const STATE_COLOR: Record<string, string> = {
  ok: '#2F9E5B',
  warn: '#D4A20F',
  down: '#D2433A',
  unknown: '#8E8C99',
  grey: '#A9A7B5',
};

// 演示数据琥珀描边（[演示] 双打标联动）
export const DEMO_COLOR = '#C27C2C';

// 薰衣草紫主强调色（用于图表、高亮）
export const PRIMARY_ACCENT = '#6C5CE7';

// 图画布用薰衣草系中性色（与 styles.css 令牌同源）
export const CANVAS = {
  nodeStroke: '#D9D3F3',
  label: '#2B2A3D',
  labelDim: '#6E6A86',
  labelBg: 'rgba(255, 255, 255, 0.92)',
  comboFill: 'rgba(240, 237, 254, 0.70)',
  edgeUnknown: '#A9A7B5',
};
