// 版本号比较（与后端 repo.CompareVersions 同口径，H16）：去 v 前缀后逐段比较，
// 纯数字段按数值、其余按字典序；段数少者小（前缀等值时）。返回 <0 表示 a<b。
export function compareVersions(a: string, b: string): number {
  const canon = (v: string) => {
    const t = v.trim();
    return t.length >= 2 && t[0] === 'v' && t[1] >= '0' && t[1] <= '9' ? t.slice(1) : t;
  };
  const seg = (x: string, y: string): number => {
    const digits = (s: string) => s !== '' && /^\d+$/.test(s);
    if (digits(x) && digits(y)) {
      const xs = x.replace(/^0+/, '');
      const ys = y.replace(/^0+/, '');
      if (xs.length !== ys.length) return xs.length < ys.length ? -1 : 1;
      if (xs !== ys) return xs < ys ? -1 : 1;
      return 0;
    }
    if (x !== y) return x < y ? -1 : 1;
    return 0;
  };
  const as = canon(a).split('.');
  const bs = canon(b).split('.');
  for (let i = 0; i < as.length && i < bs.length; i++) {
    const c = seg(as[i], bs[i]);
    if (c !== 0) return c;
  }
  if (as.length !== bs.length) return as.length < bs.length ? -1 : 1;
  return 0;
}

// 版本列表按版本号降序（最新在最上；与后端 ListVersions 同口径，前端再兜底排一次）。
export function sortVersionsDesc<T extends { version: string; id?: number }>(arr: T[]): T[] {
  return [...arr].sort((x, y) => {
    const c = compareVersions(y.version, x.version);
    if (c !== 0) return c;
    return (y.id ?? 0) - (x.id ?? 0);
  });
}

