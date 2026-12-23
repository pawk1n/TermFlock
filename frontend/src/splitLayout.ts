// Раскладка хранит только ID панелей. Сами TerminalPane живут вне дерева:
// ни перестройка ветвей, ни разворачивание не должны закрывать поток SSH.
export const maxPanes = 4;
export type Direction = 'right' | 'down';
export type Layout = Pane | Split;
type Pane = { readonly kind: 'pane'; readonly id: number };
type Split = {
  readonly kind: 'split';
  readonly id: symbol;
  readonly direction: Direction;
  readonly ratio: number;
  readonly first: Layout;
  readonly second: Layout;
};

export function singlePane(id: number): Layout {
  return { kind: 'pane', id };
}

export function paneIds(layout: Layout): number[] {
  return layout.kind === 'pane' ? [layout.id] : [...paneIds(layout.first), ...paneIds(layout.second)];
}

// Меняем только путь к цели. После удаления панели её сосед занимает
// место родителя целиком, даже если этот сосед сам состоит из нескольких панелей.
function edit(layout: Layout, id: number | symbol, change: (node: Layout) => Layout): Layout;
function edit(layout: Layout, id: number | symbol, change: (node: Layout) => Layout | null): Layout | null;
function edit(layout: Layout, id: number | symbol, change: (node: Layout) => Layout | null): Layout | null {
  if (layout.id === id) return change(layout);
  if (layout.kind === 'pane') return layout;
  const first = edit(layout.first, id, change);
  if (!first) return layout.second;
  if (first !== layout.first) return { ...layout, first };
  const second = edit(layout.second, id, change);
  if (!second) return layout.first;
  return second === layout.second ? layout : { ...layout, second };
}

// Отказ (нет цели, повторный ID, лимит) возвращает исходную раскладку.
export function splitPane(layout: Layout, target: number, newId: number, direction: Direction): Layout {
  const ids = paneIds(layout);
  if (ids.length >= maxPanes || ids.includes(newId)) return layout;
  return edit(layout, target, first => ({
    kind: 'split', id: Symbol(), direction, ratio: 0.5, first, second: singlePane(newId)
  }));
}

// Замена пустой панели не создаёт нового разделения и допустима даже на лимите.
export function replacePane(layout: Layout, target: number, newId: number): Layout {
  if (paneIds(layout).includes(newId)) return layout;
  return edit(layout, target, () => singlePane(newId));
}

// null означает, что во вкладке не осталось панелей.
export function removePane(layout: Layout, id: number): Layout | null {
  return edit(layout, id, () => null);
}

type Size = { width: number; height: number };
export type Rect = Size & { x: number; y: number };
export type Divider = Rect & {
  id: symbol;
  direction: Direction;
  ratio: number;
  // Координаты в рабочей области, не относительно окна или вложенной панели.
  origin: number;
  span: number;
  min: number;
  max: number;
};
export type Arrangement = Size & {
  panes: Map<number, Rect>;
  dividers: Divider[];
};

const paneMin: Size = { width: 300, height: 180 };
const gap = 1; // Ширина линии. Область захвата расширяется в CSS.

function minimum(layout: Layout): Size {
  if (layout.kind === 'pane') return paneMin;
  const a = minimum(layout.first);
  const b = minimum(layout.second);
  return layout.direction === 'right'
    ? { width: a.width + gap + b.width, height: Math.max(a.height, b.height) }
    : { width: Math.max(a.width, b.width), height: a.height + gap + b.height };
}

function clamp(value: number, min: number, max: number) {
  return Math.max(min, Math.min(max, value));
}

// Плоский результат для позиционирования по ID. Если места не хватает,
// контейнер сможет прокрутить область, не сжимая PTY до нулевого размера.
// Разворачивание — только способ показа, исходное дерево не изменяется.
export function arrange(layout: Layout, viewport: Size, maximized?: number): Arrangement {
  const root = maximized !== undefined && paneIds(layout).includes(maximized)
    ? singlePane(maximized) : layout;
  const minSize = minimum(root);
  const width = Math.max(minSize.width, Math.floor(viewport.width));
  const height = Math.max(minSize.height, Math.floor(viewport.height));
  const panes = new Map<number, Rect>();
  const dividers: Divider[] = [];

  function place(node: Layout, rect: Rect) {
    if (node.kind === 'pane') {
      panes.set(node.id, rect);
      return;
    }
    const across = node.direction === 'right';
    const axis = across ? 'x' : 'y';
    const size = across ? 'width' : 'height';
    const origin = rect[axis];
    const span = rect[size] - gap;
    const min = origin + minimum(node.first)[size];
    const max = origin + span - minimum(node.second)[size];
    const position = clamp(origin + Math.round(span * node.ratio), min, max);
    dividers.push({
      ...rect, [axis]: position, [size]: gap,
      id: node.id, direction: node.direction, ratio: node.ratio, origin, span, min, max
    });
    place(node.first, { ...rect, [size]: position - origin });
    place(node.second, { ...rect, [axis]: position + gap, [size]: origin + span - position });
  }

  place(root, { x: 0, y: 0, width, height });
  return { width, height, panes, dividers };
}

function setRatio(layout: Layout, id: symbol, ratio: number): Layout {
  return edit(layout, id, node =>
    node.kind === 'split' && node.ratio !== ratio ? { ...node, ratio } : node);
}

// Снимок действителен до изменения размеров контейнера или родительской
// области. При таком изменении UI завершает жест. ID удалённых границ
// не переиспользуются, поэтому старое событие не сдвинет новую границу.
export function moveDivider(layout: Layout, divider: Divider, position: number): Layout {
  if (!Number.isFinite(position) || divider.min === divider.max) return layout;
  const limited = clamp(Math.round(position), divider.min, divider.max);
  // Снимок разделителя берётся в начале жеста. При возврате указателя
  // восстанавливаем исходную долю, а не её округлённое значение в пикселях.
  const start = divider.direction === 'right' ? divider.x : divider.y;
  const ratio = limited === start ? divider.ratio : (limited - divider.origin) / divider.span;
  return setRatio(layout, divider.id, ratio);
}

export function resetDivider(layout: Layout, id: symbol): Layout {
  return setRatio(layout, id, 0.5);
}
