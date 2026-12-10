// i18n —— 全站中英切换（第四包件一·7，用户 2026-11-27 亲定）：一键切换、即时生效、用户级持久化。
// 持久化两层：浏览器 localStorage（即时、免登录模式下也生效）＋ 后端 /api/me/preferences
// （按用户存，换浏览器跟着走）；启动时后端有记录以后端为准。
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { getMyPreferences, putMyPreferences } from '../api/client';
import { zh, type MsgKey } from './zh';
import { en } from './en';
import { setCurrentLang, type Lang } from './tr';

export type { Lang } from './tr';
export { tr } from './tr';

const DICTS: Record<Lang, Record<MsgKey, string>> = { zh, en };
const LS_LANG = 'mibui.lang';

function readLang(): Lang {
  let l: Lang = 'zh';
  try {
    l = localStorage.getItem(LS_LANG) === 'en' ? 'en' : 'zh';
  } catch {
    /* 存储不可用按中文 */
  }
  setCurrentLang(l);
  return l;
}

export function translate(lang: Lang, key: MsgKey, vars?: Record<string, string | number>): string {
  let s = DICTS[lang][key] ?? DICTS.zh[key] ?? key;
  if (vars) for (const [k, v] of Object.entries(vars)) s = s.split(`{${k}}`).join(String(v));
  return s;
}

interface I18nCtx {
  lang: Lang;
  setLang: (l: Lang) => void;
  t: (key: MsgKey, vars?: Record<string, string | number>) => string;
  /** 双轨名：中文模式取中文名（空则回退原名），英文模式取英文名/原名 */
  pick: (zhName: string | undefined, enName: string | undefined, fallback?: string) => string;
}

const Ctx = createContext<I18nCtx>({
  lang: 'zh',
  setLang: () => {},
  t: (k, v) => translate('zh', k, v),
  pick: (z, e, f) => z || e || f || '',
});

export function LangProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(readLang);

  useEffect(() => {
    document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
  }, [lang]);

  useEffect(() => {
    let alive = true;
    getMyPreferences()
      .then((r) => {
        const v = r.data?.lang;
        if (alive && r.persisted && (v === 'zh' || v === 'en')) {
          setCurrentLang(v);
          setLangState(v);
          try { localStorage.setItem(LS_LANG, v); } catch { /* 存储不可用时仅内存生效 */ }
        }
      })
      .catch(() => { /* 后端不可用时沿用本地 */ });
    return () => { alive = false; };
  }, []);

  const setLang = useCallback((l: Lang) => {
    setCurrentLang(l);
    setLangState(l);
    try { localStorage.setItem(LS_LANG, l); } catch { /* 存储不可用时仅内存生效 */ }
    putMyPreferences({ lang: l }).catch(() => { /* 后端失败不影响即时生效 */ });
  }, []);

  const value = useMemo<I18nCtx>(() => ({
    lang,
    setLang,
    t: (key, vars) => translate(lang, key, vars),
    pick: (zhName, enName, fallback) => (lang === 'en' ? enName || fallback || zhName || '' : zhName || fallback || enName || ''),
  }), [lang, setLang]);

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useI18n(): I18nCtx {
  return useContext(Ctx);
}

/** 顶栏语言切换钮：一键在中文 / English 间切换 */
export function LangSwitch() {
  const { lang, setLang, t } = useI18n();
  const next: Lang = lang === 'zh' ? 'en' : 'zh';
  return (
    <button
      type="button"
      onClick={() => setLang(next)}
      aria-label={t('app.lang.switch')}
      title={t('app.lang.switch')}
      className="flex h-9 cursor-pointer items-center gap-1 rounded-xl border border-border bg-card px-2.5 text-[12px] font-medium shadow-[var(--shadow-soft)] hover:text-[var(--accent-text)]"
    >
      <span className={lang === 'zh' ? 'text-foreground' : 'text-muted-foreground'}>中</span>
      <span className="text-[var(--subtle-foreground)]">/</span>
      <span className={lang === 'en' ? 'text-foreground' : 'text-muted-foreground'}>EN</span>
    </button>
  );
}
