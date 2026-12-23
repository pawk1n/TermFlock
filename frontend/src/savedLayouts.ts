import { endpoint } from './endpoint.ts';
import type { Profile } from './library';
import { maxPanes, paneIds, singlePane, type Direction, type Layout } from './splitLayout.ts';
import { createPane, paneLimit, type Workspace } from './workspace.ts';

type Tree = { kind: 'pane'; profileId: number }
  | { kind: 'split'; direction: Direction; ratio: number; first: Tree; second: Tree };
export type SavedLayout = { current: number; tabs: { focused: number; tree: Tree }[] };

// Не сериализуем объект сеанса: только геометрия и ссылки на сохранённые профили.
// Позиции вкладки и фокуса не зависят от ID конкретного запуска приложения.
export function captureLayout(w: Workspace, profiles: readonly Profile[]): SavedLayout {
  const addresses = new Map(profiles.map(p => [p.id, endpoint(p)]));
  const links = new Map(w.panes.map(p => [p.id, p.address && addresses.get(p.profileId) === p.address ? p.profileId : 0]));
  function save(node: Layout): Tree {
    if (node.kind === 'pane') return { kind: 'pane', profileId: links.get(node.id) ?? 0 };
    return { kind: 'split', direction: node.direction, ratio: node.ratio, first: save(node.first), second: save(node.second) };
  }
  return {
    current: w.tabs.findIndex(tab => tab.id === w.current),
    tabs: w.tabs.map(tab => ({ focused: paneIds(tab.layout).indexOf(tab.focused), tree: save(tab.layout) }))
  };
}

export function restoreLayout(w: Workspace, saved: SavedLayout, profiles: readonly Profile[]): Workspace {
  const invalid = () => new Error('Не удалось прочитать раскладку рабочего пространства.');
  if (!Array.isArray(saved?.tabs) || !Number.isInteger(saved.current) || saved.current < 0 ||
      saved.current >= saved.tabs.length || saved.tabs.length > paneLimit) throw invalid();
  const known = new Map(profiles.map(p => [p.id, p]));
  let seq = w.seq;
  const panes = [...w.panes];
  const tabs = saved.tabs.map(tab => {
    const id = seq++;
    const ids: number[] = [];
    function load(node: Tree, depth: number): Layout {
      if (!node || depth >= maxPanes) throw invalid();
      if (node.kind === 'pane') {
        if (ids.length >= maxPanes) throw invalid();
        if (panes.length >= paneLimit) throw new Error(`Недостаточно места: максимум ${paneLimit} панелей. Закройте лишние вкладки.`);
        const key = node.profileId ?? 0;
        if (!Number.isSafeInteger(key) || key < 0) throw invalid();
        const profile = key ? known.get(key) : undefined;
        const pane = createPane(seq++, profile && { ...profile });
        pane.manual = true;
        if (profile) {
          pane.profileId = profile.id;
          pane.address = endpoint(profile);
        }
        ids.push(pane.id);
        panes.push(pane);
        return singlePane(pane.id);
      }
      if (node.kind !== 'split' || !['right', 'down'].includes(node.direction) ||
          !Number.isFinite(node.ratio) || node.ratio <= 0 || node.ratio >= 1) throw invalid();
      return { kind: 'split', id: Symbol(), direction: node.direction, ratio: node.ratio,
        first: load(node.first, depth + 1), second: load(node.second, depth + 1) };
    }
    const layout = load(tab?.tree, 0);
    if (!Number.isInteger(tab.focused) || !ids[tab.focused]) throw invalid();
    return { id, layout, focused: ids[tab.focused] };
  });
  return { panes, seq, tabs: [...w.tabs, ...tabs], current: tabs[saved.current].id };
}
