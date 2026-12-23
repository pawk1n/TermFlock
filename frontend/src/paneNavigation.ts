// Клавиатурная навигация по прямоугольникам из arrange(). Функция чистая:
// она только выбирает соседа, а фокус и раскладку меняет вызывающий код.
import type { Rect } from './splitLayout.ts';

type Axis = 'x' | 'y';

// Ось движения и знак направления для четырёх стрелок. Map, а не объект:
// ключ приходит из KeyboardEvent.key, и «constructor» не должен находить метод.
const moves: ReadonlyMap<string, readonly [Axis, boolean]> = new Map([
  ['ArrowLeft', ['x', false]],
  ['ArrowRight', ['x', true]],
  ['ArrowUp', ['y', false]],
  ['ArrowDown', ['y', true]]
]);

const start = (r: Rect, axis: Axis) => r[axis];
const end = (r: Rect, axis: Axis) => r[axis] + (axis === 'x' ? r.width : r.height);
const center = (r: Rect, axis: Axis) => (start(r, axis) + end(r, axis)) / 2;

// Сосед в направлении стрелки — панель по ту сторону с положительным поперечным
// перекрытием. Ближайшая смежная граница, затем максимальное перекрытие, затем
// ближайший к центру исходной панели; при равенстве — первая по порядку Map.
// Без wrap: неподходящая клавиша, нет текущей панели или соседа — undefined.
export function neighbor(panes: ReadonlyMap<number, Rect>, from: number, key: string): number | undefined {
  const source = panes.get(from);
  const move = moves.get(key);
  if (!source || !move) return undefined;
  const [axis, forward] = move;
  const across = axis === 'x' ? 'y' : 'x';
  // Край исходной панели в направлении движения.
  const edge = forward ? end(source, axis) : start(source, axis);
  const middle = center(source, across);

  const candidates: { id: number; gap: number; overlap: number; offset: number }[] = [];
  for (const [id, rect] of panes) {
    if (id === from) continue;
    // Зазор до обращённого к исходной края кандидата; отрицательный — не в ту сторону.
    const gap = forward ? start(rect, axis) - edge : edge - end(rect, axis);
    if (gap < 0) continue;
    // Общая длина проекций на поперечную ось; нулевая — панель по диагонали.
    const overlap = Math.min(end(source, across), end(rect, across))
      - Math.max(start(source, across), start(rect, across));
    if (overlap <= 0) continue;
    candidates.push({ id, gap, overlap, offset: Math.abs(center(rect, across) - middle) });
  }
  // Сортировка устойчива: при полном равенстве остаётся первая по порядку Map.
  candidates.sort((a, b) => a.gap - b.gap || b.overlap - a.overlap || a.offset - b.offset);
  return candidates[0]?.id;
}
