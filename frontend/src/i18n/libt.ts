// i18n/libt.ts —— lib/api 纯函数层的字典取词（无 React、无 api 客户端依赖，不引环）。
// lib/api 模块不能挂 useI18n（React hook），也不能 import i18n/index.tsx（它引 api/client.ts 会成环）；
// 此文件只依赖 zh/en/tr 三个叶子模块，lib/api 引它安全。缺省语言恒为中文（node:test 未设语言时断言不变）。
// 取词语义与 i18n/index.tsx 的 translate() 一致：按当前语言查合并表；缺键回退 zh 轨，再缺回退键名。
import { zh, type MsgKey } from './zh';
import { en } from './en';
import { currentLang, type Lang } from './tr';

const DICTS: Record<Lang, Record<MsgKey, string>> = { zh, en };

function fill(s: string, vars?: Record<string, string | number | null | undefined>): string {
  if (!vars) return s;
  let out = s;
  for (const [k, v] of Object.entries(vars)) out = out.split(`{${k}}`).join(v == null ? '' : String(v));
  return out;
}

/** lib/api 层字典取词：按当前语言查 zh/en 合并表；缺键回退 zh 轨，再缺回退键名。 */
export function libT(key: MsgKey, vars?: Record<string, string | number | null | undefined>): string {
  return fill(DICTS[currentLang()][key] ?? DICTS.zh[key] ?? key, vars);
}
