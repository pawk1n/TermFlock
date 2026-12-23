// Рабочая область: вкладки с раскладками панелей и общий список панелей.
// Операции чистые: отказ, запоздалое событие по старому ID и отсутствие
// изменений возвращают исходное состояние по ссылке. UI импортируется только
// как тип: модуль работает и под Node.
import type { Profile } from './library';
import {
  moveDivider, paneIds, removePane, replacePane, resetDivider, singlePane, splitPane,
  type Direction, type Divider, type Layout
} from './splitLayout.ts';

export type PaneState = {
  title: string;
  status: 'idle' | 'connecting' | 'active';
  pending: boolean;
  error: boolean;
  lost: boolean;
  transferring: boolean;
  empty: boolean;
  profileId: number;
  address: string;
};

export type Pane = PaneState & { id: number; initial?: Profile; manual?: boolean };

// Вкладка знает только раскладку из ID панелей и сфокусированную панель.
export type WorkspaceTab = { id: number; layout: Layout; focused: number; maximized?: boolean };

export type Workspace = {
  tabs: readonly WorkspaceTab[];
  // Все панели в порядке создания: порядок не зависит от вкладок и фокуса.
  panes: readonly Pane[];
  // ID активной вкладки.
  current: number;
  // Счётчик: следующий свободный ID, общий для вкладок и панелей.
  seq: number;
};

// Лимит панелей на всё приложение; на вкладку его ограничивает splitLayout.
export const paneLimit = 50;

// Начальное состояние панели.
export function createPane(id: number, initial?: Profile): Pane {
  return { id, initial, title: initial?.name || 'Новая сессия', status: 'idle', pending: false, error: false,
    lost: false, transferring: false, empty: !initial, profileId: 0, address: '' };
}

// Новая вкладка с одной панелью в конце списка; она становится активной.
function appendTab(w: Workspace, initial?: Profile): Workspace {
  const tab: WorkspaceTab = { id: w.seq, layout: singlePane(w.seq + 1), focused: w.seq + 1 };
  return { tabs: [...w.tabs, tab], panes: [...w.panes, createPane(tab.focused, initial)],
    current: tab.id, seq: w.seq + 2 };
}

// Вкладка, в раскладке которой лежит панель.
function owner(w: Workspace, id: number): WorkspaceTab | undefined {
  return w.tabs.find(t => paneIds(t.layout).includes(id));
}

export function createWorkspace(): Workspace {
  return appendTab({ tabs: [], panes: [], current: 0, seq: 1 });
}

export function activeTab(w: Workspace): WorkspaceTab {
  const tab = w.tabs.find(t => t.id === w.current);
  if (!tab) throw new Error(`Активная вкладка ${w.current} не найдена.`);
  return tab;
}

export function openTab(w: Workspace, initial?: Profile, fresh = false): Workspace {
  const tab = activeTab(w);
  const focused = w.panes.find(p => p.id === tab.focused);
  // Профиль занимает пустую сфокусированную панель: новая панель с другим ID
  // встаёт на её место, вкладка и соседи не меняются. Лимит не мешает:
  // количество панелей не растёт.
  if (initial && !fresh && focused?.empty) {
    const id = w.seq;
    return {
      ...w, seq: id + 1,
      panes: [...w.panes.filter(p => p !== focused), createPane(id, initial)],
      tabs: w.tabs.map(t => t === tab
        ? { ...t, focused: id, layout: replacePane(t.layout, focused.id, id) } : t)
    };
  }
  return w.panes.length >= paneLimit ? w : appendTab(w, initial);
}

export function selectPane(w: Workspace, id: number): Workspace {
  const tab = owner(w, id);
  if (!tab) return w;
  if (tab.focused === id) return tab.id === w.current ? w : { ...w, current: tab.id };
  return { ...w, current: tab.id, tabs: w.tabs.map(t => t === tab ? { ...t, focused: id } : t) };
}

export function updatePane(w: Workspace, id: number, state: PaneState): Workspace {
  const pane = w.panes.find(p => p.id === id);
  // Запоздалое событие по закрытой или заменённой панели и уже актуальное
  // состояние ничего не меняют.
  if (!pane) return w;
  const same = (Object.keys(state) as Array<keyof PaneState>).every(k => pane[k] === state[k]);
  if (same) return w;
  return { ...w, panes: w.panes.map(p => p === pane ? { ...pane, ...state } : p) };
}

// Вкладка после удаления панели; null — панелей не осталось. Фокус переходит
// к следующей панели раскладки, а если удалена последняя — к предыдущей.
function withoutPane(tab: WorkspaceTab, id: number): WorkspaceTab | null {
  const layout = removePane(tab.layout, id);
  if (!layout) return null;
  const ids = paneIds(tab.layout);
  const at = ids.indexOf(id);
  const focused = tab.focused === id ? (ids[at + 1] ?? ids[at - 1]) : tab.focused;
  const maximized = tab.maximized && tab.focused !== id && layout.kind === 'split';
  return { ...tab, layout, focused, maximized };
}

export function closePane(w: Workspace, id: number): Workspace {
  const tab = owner(w, id);
  if (!tab) return w; // панель уже закрыта
  const panes = w.panes.filter(p => p.id !== id);
  const rest = withoutPane(tab, id);
  // Вкладка без панелей закрывается.
  return rest ? { ...w, panes, tabs: w.tabs.map(t => t === tab ? rest : t) } : dropTab(w, tab, panes);
}

// Вкладка без панелей закрывается; активной становится соседка справа,
// а если закрывали последнюю — слева. Последняя вкладка приложения
// заменяется новой пустой.
function dropTab(w: Workspace, tab: WorkspaceTab, panes: readonly Pane[]): Workspace {
  const index = w.tabs.indexOf(tab);
  const tabs = w.tabs.filter(t => t !== tab);
  const rest = { ...w, tabs, panes };
  if (!tabs.length) return appendTab(rest);
  return w.current === tab.id ? { ...rest, current: tabs[Math.min(index, tabs.length - 1)].id } : rest;
}

// Вкладка закрывается вместе со всеми панелями за один переход. Какую вкладку
// показать следующей и что делать с последней, решает dropTab. Подтверждение — в UI.
export function closeTab(w: Workspace, tabId: number): Workspace {
  const tab = w.tabs.find(t => t.id === tabId);
  if (!tab) return w;
  const ids = paneIds(tab.layout);
  return dropTab(w, tab, w.panes.filter(p => !ids.includes(p.id)));
}

export function moveTab(w: Workspace, tabId: number, dropIndex: number): Workspace {
  const from = w.tabs.findIndex(t => t.id === tabId);
  // dropIndex — промежуток между вкладками (0..length) до перемещения.
  if (from < 0 || !Number.isInteger(dropIndex) || dropIndex < 0 || dropIndex > w.tabs.length
    || dropIndex === from || dropIndex === from + 1) return w;
  const tabs = [...w.tabs];
  const [tab] = tabs.splice(from, 1);
  tabs.splice(dropIndex > from ? dropIndex - 1 : dropIndex, 0, tab);
  return { ...w, tabs };
}

export function splitActive(w: Workspace, direction: Direction, initial?: Profile): Workspace {
  const tab = activeTab(w);
  // Лимит вкладки (4 панели) проверяет splitPane: она возвращает ту же раскладку.
  if (w.panes.length >= paneLimit) return w;
  const id = w.seq;
  const layout = splitPane(tab.layout, tab.focused, id, direction);
  if (layout === tab.layout) return w;
  return { ...w, seq: id + 1, panes: [...w.panes, createPane(id, initial)],
    tabs: w.tabs.map(t => t === tab ? { ...t, layout, focused: id, maximized: false } : t) };
}

// Перенос панели в другую вкладку. Выбранная панель цели делится, как в splitActive,
// но вторая ветвь — существующая панель: она сохраняет ID, объект и место в panes,
// поэтому сеанс не переподключается и общий лимит панелей не мешает. Даже пустую
// панель цели не затираем. destination — ID вкладки, null — новая вкладка сразу
// справа от источника. Источник теряет панель по правилам closePane, а без панелей
// закрывается. Отказ возвращает исходное состояние: нет панели или вкладки, та же
// вкладка, четыре панели в цели, новая вкладка из одиночной панели.
export function movePane(w: Workspace, id: number, destination: number | null, direction: Direction = 'right'): Workspace {
  const source = owner(w, id);
  if (!source) return w;
  const tab = destination === null ? undefined : w.tabs.find(t => t.id === destination);
  if (destination !== null && !tab) return w;
  if (tab === source) return w;
  // Новая вкладка рядом с источником, где не осталось бы других панелей, ничего не меняет.
  if (!tab && source.layout.kind === 'pane') return w;
  // Четыре панели в цели — отказ: splitPane возвращает ту же раскладку.
  const layout = tab ? splitPane(tab.layout, tab.focused, id, direction) : singlePane(id);
  if (tab && layout === tab.layout) return w;
  const target: WorkspaceTab = tab ? { ...tab, layout, focused: id, maximized: false }
    : { id: w.seq, layout, focused: id };
  const rest = withoutPane(source, id);
  // panes не меняется: панель сохраняет ID, объект и место, сеанс не прерывается.
  const tabs = rest ? w.tabs.map(t => t === source ? rest : t) : w.tabs.filter(t => t !== source);
  if (tab) return { ...w, current: tab.id, tabs: tabs.map(t => t === tab ? target : t) };
  tabs.splice(w.tabs.indexOf(source) + 1, 0, target);
  return { ...w, seq: w.seq + 1, current: target.id, tabs };
}

// Разворачивается выбранная панель. При переходе в другую вкладку
// запоминаем этот режим, при новом разбиении показываем всю раскладку.
export function toggleMaximize(w: Workspace, id: number): Workspace {
  const tab = activeTab(w);
  if (tab.layout.kind === 'pane' || !paneIds(tab.layout).includes(id)) return w;
  return { ...w, tabs: w.tabs.map(t => t === tab
    ? { ...t, focused: id, maximized: !t.maximized || t.focused !== id } : t) };
}

// Позиция задана в координатах рабочей области. Без позиции — сброс 50/50.
export function resizeSplit(w: Workspace, divider: Divider, position?: number): Workspace {
  const tab = activeTab(w);
  if (tab.maximized) return w;
  const layout = position === undefined ? resetDivider(tab.layout, divider.id)
    : moveDivider(tab.layout, divider, position);
  if (layout === tab.layout) return w;
  return { ...w, tabs: w.tabs.map(t => t === tab ? { ...t, layout } : t) };
}
