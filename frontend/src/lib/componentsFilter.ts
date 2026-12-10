// 组件库汇总卡筛选联动纯逻辑：口径严格对应顶部 4 张汇总卡的统计定义，不臆造分类。
// 双语（ 件一·7； 面3 入字典）：用户可见文案走字典键（comp.*），libT 渲染/调用期取词。
import type { ComponentOut } from '../api/client';
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';

export interface DesignExtensionEntry {
  key: string;
  display_name: string;
  tier: string;
  note: string;
  origin?: string;
}

export type ComponentTableRow = ComponentOut | DesignExtensionEntry;

export type ComponentCardFilter = 'all' | 'in_library' | 'core' | 'optional' | 'design_extension';

// 筛选口径 → 字典键（文案一律走字典； 面3）
const COMPONENT_CARD_FILTER_KEY: Record<ComponentCardFilter, MsgKey> = {
  all: 'comp.tab.all',
  in_library: 'comp.stat.inLibrary',
  core: 'comp.stat.core',
  optional: 'comp.stat.optional',
  design_extension: 'comp.stat.design',
};

/** 汇总卡筛选口径名（渲染期调用，按当前语言取词） */
export function componentCardFilterLabel(filter: ComponentCardFilter): string {
  return libT(COMPONENT_CARD_FILTER_KEY[filter]);
}

// 设计扩展条目注记的字典键对照（note 本体是前端登记的中文静态文案=数据面，此处仅作键匹配取词）
const DESIGN_NOTE_KEY: Record<string, MsgKey> = {
  '暂未接入平台，部署模板定版后启用': 'comp.designNoteExt',
};

/** 设计扩展条目注记（渲染期调用；中文模式原样，英文模式取对照，无对照回退原文） */
export function designExtensionNote(note: string | undefined): string {
  return note ? (DESIGN_NOTE_KEY[note] ? libT(DESIGN_NOTE_KEY[note]) : note) : '';
}

export function isDesignExtensionEntry(row: ComponentTableRow): row is DesignExtensionEntry {
  return row.origin === undefined;
}

export function toggleComponentCardFilter(
  current: ComponentCardFilter,
  clicked: Exclude<ComponentCardFilter, 'all'>,
): ComponentCardFilter {
  return current === clicked ? 'all' : clicked;
}

export function filterComponentRows<T extends ComponentTableRow>(rows: T[], filter: ComponentCardFilter): T[] {
  switch (filter) {
    case 'all':
      return rows;
    case 'in_library':
      return rows.filter((r) => !isDesignExtensionEntry(r));
    case 'core':
      return rows.filter((r) => !isDesignExtensionEntry(r) && r.tier === 'core');
    case 'optional':
      return rows.filter((r) => !isDesignExtensionEntry(r) && (r as ComponentOut).optional === 1);
    case 'design_extension':
      return rows.filter((r) => isDesignExtensionEntry(r));
  }
}
