// Общие данные и инварианты модульных тестов рабочей области.
import assert from 'node:assert/strict';
import { activeTab, paneLimit, type PaneState, type Workspace } from './workspace.ts';
import { maxPanes, paneIds, type Layout } from './splitLayout.ts';
import type { Profile } from './library';

export const blank: PaneState = { title: 'Новая сессия', status: 'idle', pending: false, error: false, lost: false,
  transferring: false, empty: true, profileId: 0, address: '' };
export const live: PaneState = { ...blank, title: 'root@host1', status: 'active', empty: false, profileId: 1,
  address: 'root@host1:22' };
export const profile = (id: number): Profile => ({ id, name: `Сервер ${id}`, folderId: 0, favorite: false,
  lastUsed: 0, host: `host${id}`, user: 'root', port: 22, auth: 'password', keyPath: '', mfa: false });

export const paneList = (w: Workspace) => w.panes.map(p => p.id);
export const tabList = (w: Workspace) => w.tabs.map(t => t.id);

export function shape(layout: Layout): unknown {
  return layout.kind === 'pane' ? layout.id
    : [layout.direction, layout.ratio, shape(layout.first), shape(layout.second)];
}

export function deepFreeze<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    for (const key of Reflect.ownKeys(value)) {
      deepFreeze((value as Record<PropertyKey, unknown>)[key]);
    }
    Object.freeze(value);
  }
  return value;
}

export function valid(w: Workspace): Workspace {
  const ids = paneList(w);
  const tabs = tabList(w);
  assert.ok(ids.length >= 1 && ids.length <= paneLimit, 'от одной до paneLimit панелей');
  assert.deepEqual(ids, [...ids].sort((x, y) => x - y), 'панели в порядке создания');
  assert.equal(new Set([...ids, ...tabs]).size, ids.length + tabs.length,
    'ID уникальны, вкладки и панели не пересекаются');
  const placed = w.tabs.flatMap(t => paneIds(t.layout)).sort((x, y) => x - y);
  assert.deepEqual(placed, ids, 'каждая панель ровно в одной вкладке');
  for (const t of w.tabs) {
    assert.ok(paneIds(t.layout).includes(t.focused), 'фокус на панели своей вкладки');
    assert.ok(paneIds(t.layout).length <= maxPanes, 'не больше четырёх панелей во вкладке');
    if (t.maximized) assert.equal(t.layout.kind, 'split');
  }
  assert.ok(tabs.includes(w.current), 'текущая вкладка существует');
  assert.ok([...ids, ...tabs].every(id => id < w.seq), 'счётчик больше всех выданных ID');
  assert.equal(activeTab(w), w.tabs.find(t => t.id === w.current));
  return w;
}
