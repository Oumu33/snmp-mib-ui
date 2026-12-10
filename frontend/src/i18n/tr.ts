// tr.ts —— 内联双语（第四包件一·7 全站双语）：tr('中文', 'English') 按当前语言二选一。
// 不依赖 React，lib/*.ts 纯函数与 node:test 也能直接用（未设语言时恒为中文，既有断言不变）。
// 当前语言由 LangProvider 在渲染前写入；切换语言时 Provider 让路由内容整体重挂载，
// 所有 tr() 在渲染期重新求值，即时生效。
// 纪律：模块顶层常量里不许直接放 tr()（只在导入时求值一次，切语言不更新）——
// 要么改成渲染时调用的函数，要么在使用处再 tr。
//
// 带变量的文案用占位符：tr('目标 #{id} 对账完成', 'Target #{id} reconciled', { id: 3 })。

export type Lang = 'zh' | 'en';

let current: Lang = 'zh';

export function setCurrentLang(l: Lang): void {
  current = l;
}

export function currentLang(): Lang {
  return current;
}

function fill(s: string, vars?: Record<string, string | number | null | undefined>): string {
  if (!vars) return s;
  let out = s;
  for (const [k, v] of Object.entries(vars)) out = out.split(`{${k}}`).join(v == null ? '' : String(v));
  return out;
}

export function tr(zh: string, en: string, vars?: Record<string, string | number | null | undefined>): string {
  return fill(current === 'en' ? en : zh, vars);
}
