// Автотесты модели разделённого вида (первый этап). Только публичный интерфейс
// splitLayout: дерево панелей, координаты, перетаскивание границ.
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  arrange, moveDivider, paneIds, removePane, replacePane, resetDivider, singlePane, splitPane
} from './splitLayout.ts';
import type { Arrangement, Direction, Divider, Layout, Rect } from './splitLayout.ts';

type Size = { width: number; height: number };
const size: Size = { width: 1200, height: 800 };
const large: Size = { width: 1600, height: 900 };
// Минимум панели не экспортируется: здесь он закреплён как поведение.
const paneMin = { width: 300, height: 180 };

// 1 | (2 над (3 | 4)) — четыре панели, оба направления.
function four(): Layout {
  const column = splitPane(splitPane(singlePane(1), 1, 2, 'right'), 2, 3, 'down');
  return splitPane(column, 3, 4, 'right');
}

// 3 над (1 | 2) — разбиение внутри второй ветви корня «вниз».
function stacked(): Layout {
  return splitPane(splitPane(singlePane(3), 3, 1, 'down'), 1, 2, 'right');
}

function splitAt(layout: Layout, ...path: Array<'first' | 'second'>) {
  let node = layout;
  for (const step of path) node = splitAt(node)[step];
  assert.ok(node.kind === 'split', 'ожидался разделитель');
  return node;
}

function dividerOf(layout: Layout, id: symbol, viewport: Size = size): Divider {
  const divider = arrange(layout, viewport).dividers.find(d => d.id === id);
  assert.ok(divider, 'разделитель есть в раскладке');
  return divider;
}

function drag(layout: Layout, id: symbol, position: number, viewport: Size = size): Layout {
  return moveDivider(layout, dividerOf(layout, id, viewport), position);
}

// Форма дерева без ID разделителей — для сравнения структуры.
function shape(layout: Layout): unknown {
  return layout.kind === 'pane' ? layout.id
    : [layout.direction, layout.ratio, shape(layout.first), shape(layout.second)];
}

function panes(a: Arrangement): Record<number, Rect> {
  return Object.fromEntries(a.panes);
}

// Разделитель как кортеж: линия, доля, рабочие координаты и пределы.
const line = (d: Divider) =>
  [d.direction, d.x, d.y, d.width, d.height, d.ratio, d.origin, d.span, d.min, d.max];

// Любая запись во входную раскладку превращается в TypeError.
function deepFreeze<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    for (const key of Reflect.ownKeys(value)) {
      deepFreeze((value as Record<PropertyKey, unknown>)[key]);
    }
    Object.freeze(value);
  }
  return value;
}

// Панели не меньше минимума, а панели и линии целочисленны и заполняют область
// вплотную: без дыр и пересечений.
function assertTiled(a: Arrangement, what: string) {
  const rects = [...a.panes.values(), ...a.dividers];
  for (const r of rects) {
    assert.ok([r.x, r.y, r.width, r.height].every(Number.isInteger), `${what}: целые координаты`);
    assert.ok(r.width > 0 && r.height > 0, `${what}: положительный размер ${JSON.stringify(r)}`);
  }
  for (const [id, r] of a.panes) {
    assert.ok(r.width >= paneMin.width && r.height >= paneMin.height,
      `${what}: панель ${id} ${r.width}×${r.height}`);
  }
  const xs = [...new Set(rects.flatMap(r => [r.x, r.x + r.width]))].sort((p, q) => p - q);
  assert.equal(xs[0], 0, `${what}: от левого края`);
  assert.equal(xs[xs.length - 1], a.width, `${what}: до правого края`);
  for (let i = 0; i + 1 < xs.length; i++) {
    const strip = `${what}: полоса ${xs[i]}..${xs[i + 1]}`;
    const column = rects.filter(r => r.x <= xs[i] && r.x + r.width >= xs[i + 1])
      .sort((p, q) => p.y - q.y);
    let y = 0;
    for (const r of column) {
      assert.equal(r.y, y, `${strip}: стык без дыр и пересечений`);
      y += r.height;
    }
    assert.equal(y, a.height, `${strip}: заполнена до низа`);
  }
}

describe('splitPane: построение дерева', () => {
  it('одиночная панель заполняет область', () => {
    assert.deepEqual(singlePane(7), { kind: 'pane', id: 7 });
    assert.deepEqual(paneIds(singlePane(7)), [7]);
    const single = arrange(singlePane(7), size);
    assert.deepEqual([single.width, single.height, single.dividers], [1200, 800, []]);
    assert.deepEqual(panes(single), { 7: { x: 0, y: 0, width: 1200, height: 800 } });
  });

  it('вправо и вниз: цель остаётся первой, новая панель — второй, ratio 0.5', () => {
    for (const direction of ['right', 'down'] as Direction[]) {
      const layout = splitPane(singlePane(1), 1, 2, direction);
      assert.deepEqual(shape(layout), [direction, 0.5, 1, 2]);
      assert.deepEqual(paneIds(layout), [1, 2]);
    }
  });

  it('смешанное разбиение до четырёх панелей', () => {
    assert.deepEqual(shape(four()), ['right', 0.5, 1, ['down', 0.5, 2, ['right', 0.5, 3, 4]]]);
    assert.deepEqual(paneIds(four()), [1, 2, 3, 4]);
  });

  it('в сетке 2×2 изменение левой колонки не сдвигает правую', () => {
    const pair = splitPane(singlePane(1), 1, 2, 'right');
    const right = splitPane(pair, 2, 3, 'down');
    const grid = splitPane(right, 1, 4, 'down');
    assert.deepEqual(paneIds(grid), [1, 4, 2, 3]);
    const moved = drag(grid, splitAt(grid, 'first').id, 260);
    assert.equal(splitAt(moved).second, splitAt(right).second);
    const after = arrange(moved, size);
    assert.equal(after.panes.get(4)?.y, 261);
    assert.equal(after.panes.get(3)?.y, 401);
    assertTiled(after, 'сетка 2×2');
  });

  it('пятая панель, занятый ID и отсутствующая цель возвращают исходную раскладку', () => {
    const full = deepFreeze(four());
    assert.equal(splitPane(full, 1, 5, 'right'), full);
    assert.equal(splitPane(full, 3, 5, 'down'), full);
    const pair = deepFreeze(splitPane(singlePane(1), 1, 2, 'right'));
    assert.equal(splitPane(pair, 1, 2, 'down'), pair); // ID уже занят
    assert.equal(splitPane(pair, 2, 2, 'down'), pair); // newId совпадает с целью
    assert.equal(splitPane(pair, 99, 3, 'right'), pair); // цели нет
    assert.deepEqual(shape(pair), ['right', 0.5, 1, 2]);
    assert.deepEqual(paneIds(pair), [1, 2]);
  });

  it('замена листа не меняет соседние ветви и невозможна с занятым ID', () => {
    const full = deepFreeze(four());
    assert.equal(replacePane(full, 1, 4), full);
    assert.equal(replacePane(full, 99, 5), full);
    const next = replacePane(full, 1, 5);
    assert.deepEqual(paneIds(next), [5, 2, 3, 4]);
    assert.equal(splitAt(next).second, splitAt(full).second);
  });

  it('меняется только путь к цели, нетронутые ветви — те же объекты', () => {
    const pair = splitPane(singlePane(1), 1, 2, 'right');
    const layout = splitPane(pair, 2, 3, 'down');
    assert.notEqual(layout, pair);
    assert.equal(splitAt(layout).id, splitAt(pair).id);
    assert.equal(splitAt(layout).first, splitAt(pair).first);
    assert.equal(splitAt(layout, 'second').first, splitAt(pair).second); // цель — первая ветвь
    assert.deepEqual(shape(pair), ['right', 0.5, 1, 2]);
    assert.deepEqual(shape(layout), ['right', 0.5, 1, ['down', 0.5, 2, 3]]);
  });
});

describe('removePane: удаление и схлопывание', () => {
  it('сосед занимает место родителя целиком, тем же объектом', () => {
    const layout = deepFreeze(four());
    const root = splitAt(layout);
    const inner = splitAt(layout, 'second', 'second');
    const removed = removePane(layout, 2); // 1 | (3 | 4)
    assert.ok(removed);
    assert.deepEqual(shape(removed), ['right', 0.5, 1, ['right', 0.5, 3, 4]]);
    assert.equal(splitAt(removed).id, root.id);
    assert.equal(splitAt(removed).first, root.first);
    assert.equal(splitAt(removed).second, inner);
    assert.deepEqual(paneIds(removed), [1, 3, 4]);
    const only = removePane(removed, 1); // 3 | 4
    assert.ok(only);
    assert.equal(only, inner);
    assert.equal(removePane(only, 3), inner.second); // 4
    assert.equal(removePane(inner.second, 4), null); // панелей не осталось
    assert.deepEqual(shape(layout), ['right', 0.5, 1, ['down', 0.5, 2, ['right', 0.5, 3, 4]]]);
  });

  it('последняя панель даёт null, отсутствующая ничего не меняет', () => {
    assert.equal(removePane(singlePane(1), 1), null);
    const pair = deepFreeze(splitPane(singlePane(1), 1, 2, 'right'));
    assert.equal(removePane(pair, 99), pair);
    assert.deepEqual(removePane(pair, 1), { kind: 'pane', id: 2 });
    assert.deepEqual(removePane(pair, 2), { kind: 'pane', id: 1 });
    assert.deepEqual(shape(pair), ['right', 0.5, 1, 2]);
  });
});

describe('arrange: координаты', () => {
  it('делит область пополам линией 1 px; границы — минимумы соседей', () => {
    const right = splitPane(singlePane(1), 1, 2, 'right');
    const a = arrange(right, size);
    assert.deepEqual([a.width, a.height], [1200, 800]);
    assert.deepEqual(panes(a), {
      1: { x: 0, y: 0, width: 600, height: 800 },
      2: { x: 601, y: 0, width: 599, height: 800 }
    });
    assert.deepEqual(a.dividers, [{
      x: 600, y: 0, width: 1, height: 800, id: splitAt(right).id, direction: 'right',
      ratio: 0.5, origin: 0, span: 1199, min: 300, max: 899
    }]);
    const down = splitPane(singlePane(1), 1, 2, 'down');
    const b = arrange(down, size);
    assert.deepEqual(panes(b), {
      1: { x: 0, y: 0, width: 1200, height: 400 },
      2: { x: 0, y: 401, width: 1200, height: 399 }
    });
    assert.deepEqual(b.dividers, [{
      x: 0, y: 400, width: 1200, height: 1, id: splitAt(down).id, direction: 'down',
      ratio: 0.5, origin: 0, span: 799, min: 180, max: 619
    }]);
  });

  it('вложенные разделители смещены, следуют за внешним и хранят свои границы', () => {
    const layout = four();
    const root = splitAt(layout);
    const middle = splitAt(layout, 'second');
    const inner = splitAt(layout, 'second', 'second');
    const a = arrange(layout, large);
    assert.deepEqual([...a.panes.keys()], [1, 2, 3, 4]);
    assert.deepEqual(panes(a), {
      1: { x: 0, y: 0, width: 800, height: 900 },
      2: { x: 801, y: 0, width: 799, height: 450 },
      3: { x: 801, y: 451, width: 399, height: 449 },
      4: { x: 1201, y: 451, width: 399, height: 449 }
    });
    assert.deepEqual(a.dividers.map(d => [d.id, ...line(d)]), [
      [root.id, 'right', 800, 0, 1, 900, 0.5, 0, 1599, 300, 998],
      [middle.id, 'down', 801, 450, 799, 1, 0.5, 0, 899, 180, 719],
      [inner.id, 'right', 1200, 451, 1, 449, 0.5, 801, 798, 1101, 1299]
    ]);

    // Внешняя граница ушла влево: вложенные линии сместились, ID сохранились.
    const moved = drag(layout, root.id, 500, large);
    const m = arrange(moved, large);
    assert.deepEqual(m.dividers.map(d => [d.id, ...line(d)]), [
      [root.id, 'right', 500, 0, 1, 900, 500 / 1599, 0, 1599, 300, 998],
      [middle.id, 'down', 501, 450, 1099, 1, 0.5, 0, 899, 180, 719],
      [inner.id, 'right', 1050, 451, 1, 449, 0.5, 501, 1098, 801, 1299]
    ]);
    assert.deepEqual(panes(m)[3], { x: 501, y: 451, width: 549, height: 449 });
    assert.deepEqual(panes(m)[4], { x: 1051, y: 451, width: 549, height: 449 });

    // Внешняя граница уходит вправо ровно до минимума вложенной раскладки.
    const edge = arrange(drag(layout, root.id, 5000, large), large);
    assert.deepEqual(panes(edge), {
      1: { x: 0, y: 0, width: 998, height: 900 },
      2: { x: 999, y: 0, width: 601, height: 450 },
      3: { x: 999, y: 451, width: 300, height: 449 },
      4: { x: 1300, y: 451, width: 300, height: 449 }
    });
    assert.deepEqual(edge.dividers.map(line), [
      ['right', 998, 0, 1, 900, 998 / 1599, 0, 1599, 300, 998],
      ['down', 999, 450, 601, 1, 0.5, 0, 899, 180, 719],
      ['right', 1299, 451, 1, 449, 0.5, 999, 600, 1299, 1299]
    ]);
  });

  it('внешняя граница уступает место ради минимума вложенной раскладки', () => {
    const layout = four();
    const a = arrange(layout, size);
    // Половина от 1200 — это 600, но правой ветви нужен минимум 601 (300 + 1 + 300).
    assert.deepEqual(panes(a), {
      1: { x: 0, y: 0, width: 598, height: 800 },
      2: { x: 599, y: 0, width: 601, height: 400 },
      3: { x: 599, y: 401, width: 300, height: 399 },
      4: { x: 900, y: 401, width: 300, height: 399 }
    });
    assert.deepEqual(a.dividers.map(line), [
      ['right', 598, 0, 1, 800, 0.5, 0, 1199, 300, 598], // max = 1199 − 601
      ['down', 599, 400, 601, 1, 0.5, 0, 799, 180, 619],
      ['right', 899, 401, 1, 399, 0.5, 599, 600, 899, 899] // вложенной границе некуда двигаться
    ]);
  });

  it('маленькая область расширяется до минимума, дробная округляется вниз', () => {
    const single = arrange(singlePane(1), { width: 100, height: 50 });
    assert.deepEqual([single.width, single.height, single.dividers], [300, 180, []]);
    assert.deepEqual(panes(single), { 1: { x: 0, y: 0, width: 300, height: 180 } });
    const pair = splitPane(singlePane(1), 1, 2, 'right');
    const tiny = arrange(pair, { width: 400, height: 100 });
    assert.deepEqual([tiny.width, tiny.height], [601, 180]);
    assert.deepEqual(panes(tiny), {
      1: { x: 0, y: 0, width: 300, height: 180 },
      2: { x: 301, y: 0, width: 300, height: 180 }
    });
    assert.deepEqual(tiny.dividers.map(line), [['right', 300, 0, 1, 180, 0.5, 0, 600, 300, 300]]);
    const exact = arrange(pair, { width: 601, height: 180 });
    assert.deepEqual([exact.width, exact.height], [601, 180]);
    const fractional = arrange(singlePane(1), { width: 1200.9, height: 800.9 });
    assert.deepEqual([fractional.width, fractional.height], [1200, 800]);
  });

  it('соотношение сохраняется при изменении размеров, сброс возвращает половину', () => {
    const layout = splitPane(singlePane(1), 1, 2, 'right');
    const id = splitAt(layout).id;
    const moved = drag(layout, id, 300); // 300 из 1199
    assert.notEqual(moved, layout);
    assert.deepEqual(shape(moved), ['right', 300 / 1199, 1, 2]);
    assert.equal(dividerOf(moved, id).x, 300);
    assert.equal(dividerOf(moved, id, large).x, 400); // round(1599 · 300 / 1199)
    assert.equal(dividerOf(moved, id, { width: 2000, height: 1000 }).x, 500);
    assert.equal(dividerOf(moved, id, { width: 1000, height: 600 }).x, 300); // 250 меньше минимума
    const reset = resetDivider(moved, id);
    assert.deepEqual(shape(reset), ['right', 0.5, 1, 2]);
    assert.equal(dividerOf(reset, id).x, 600);
    assert.equal(dividerOf(reset, id, large).x, 800);
    assert.equal(dividerOf(reset, id, { width: 2000, height: 1000 }).x, 1000);
    assert.equal(dividerOf(reset, id, { width: 1000, height: 600 }).x, 500);
    assert.equal(resetDivider(reset, id), reset); // уже 0.5 — тот же объект
    assert.equal(resetDivider(moved, Symbol()), moved); // незнакомый разделитель
  });

  it('разворачивание показывает одну панель целиком и не меняет раскладку', () => {
    const base = four();
    const layout = deepFreeze(drag(base, splitAt(base).id, 500, large));
    const normal = arrange(layout, large);
    const wide = arrange(layout, large, 3);
    assert.deepEqual([...wide.panes], [[3, { x: 0, y: 0, width: 1600, height: 900 }]]);
    assert.deepEqual([wide.width, wide.height, wide.dividers], [1600, 900, []]);
    // Развёрнутой панели не нужен запас на минимумы остальной раскладки.
    const small = arrange(layout, { width: 800, height: 500 }, 3);
    assert.deepEqual([...small.panes], [[3, { x: 0, y: 0, width: 800, height: 500 }]]);
    assert.deepEqual([small.width, small.height], [800, 500]);
    assert.deepEqual(arrange(layout, large, 99), normal); // такой панели нет — показываем всё
    assert.deepEqual(arrange(layout, large, undefined), normal);
    assert.deepEqual(shape(layout), ['right', 500 / 1599, 1, ['down', 0.5, 2, ['right', 0.5, 3, 4]]]);
  });

  it('целочисленное покрытие без дыр и пересечений, панели не меньше минимума', () => {
    const layouts = {
      single: singlePane(1),
      pair: splitPane(singlePane(1), 1, 2, 'down'),
      four: four(),
      stacked: stacked()
    };
    const sizes: Size[] = [
      size, large, { width: 601, height: 180 }, { width: 902, height: 361 },
      { width: 1000.5, height: 700.25 }, { width: 200, height: 100 }, { width: 1203, height: 361 }
    ];
    for (const [name, layout] of Object.entries(layouts)) {
      for (const viewport of sizes) {
        const what = `${name} ${viewport.width}×${viewport.height}`;
        assertTiled(arrange(layout, viewport), what);
        assertTiled(arrange(layout, viewport, 1), `${what} развёрнуто`);
      }
      for (const d of arrange(layout, large).dividers) {
        for (const position of [d.min, d.max]) {
          const moved = drag(layout, d.id, position, large);
          assertTiled(arrange(moved, large), `${name} граница на ${position}`);
          assertTiled(arrange(moved, size), `${name} граница на ${position}, затем 1200×800`);
        }
      }
    }
  });
});

describe('moveDivider и resetDivider', () => {
  it('ограничивается минимумами соседей и округляет позицию', () => {
    const layout = splitPane(singlePane(1), 1, 2, 'right');
    const id = splitAt(layout).id;
    const left = drag(layout, id, -1000);
    assert.deepEqual(panes(arrange(left, size)), {
      1: { x: 0, y: 0, width: 300, height: 800 },
      2: { x: 301, y: 0, width: 899, height: 800 }
    });
    const right = drag(layout, id, 5000);
    assert.deepEqual(panes(arrange(right, size)), {
      1: { x: 0, y: 0, width: 899, height: 800 },
      2: { x: 900, y: 0, width: 300, height: 800 }
    });
    assert.equal(dividerOf(drag(layout, id, 600.4), id).x, 600);
    assert.equal(dividerOf(drag(layout, id, 600.5), id).x, 601);
    assert.equal(splitAt(left).id, id); // ID разделителя сохраняется
  });

  it('игнорирует нечисловую позицию, отсутствие изменений и неподвижную границу', () => {
    const layout = splitPane(singlePane(1), 1, 2, 'right');
    const divider = dividerOf(layout, splitAt(layout).id);
    for (const position of [NaN, Infinity, -Infinity, 600, 600.4, 599.5]) {
      assert.equal(moveDivider(layout, divider, position), layout, `позиция ${position}`);
    }
    const fixed = arrange(layout, { width: 601, height: 180 }).dividers[0];
    assert.equal(moveDivider(layout, fixed, 400), layout);
    assert.equal(moveDivider(layout, fixed, 300), layout);
  });

  it('устаревшее событие не двигает новую границу той же панели', () => {
    const first = splitPane(singlePane(1), 1, 2, 'right');
    const stale = dividerOf(first, splitAt(first).id);
    const rest = removePane(first, 2);
    assert.ok(rest);
    const second = splitPane(rest, 1, 2, 'right');
    assert.notEqual(splitAt(second).id, stale.id);
    assert.equal(moveDivider(second, stale, 300), second);
    assert.equal(resetDivider(second, stale.id), second);
    assert.equal(dividerOf(second, splitAt(second).id).x, 600);

    const nested = splitPane(first, 2, 3, 'down'); // 1 | (2 над 3)
    const inner = dividerOf(nested, splitAt(nested, 'second').id);
    const collapsed = removePane(nested, 3);
    assert.ok(collapsed);
    assert.equal(moveDivider(collapsed, inner, 300), collapsed);
    assert.deepEqual(shape(collapsed), ['right', 0.5, 1, 2]);
  });

  it('в одном жесте с одним снимком позиция абсолютна, а возврат к началу восстанавливает долю', () => {
    const layout = splitPane(singlePane(1), 1, 2, 'right');
    const snapshot = dividerOf(layout, splitAt(layout).id); // x = 600, ratio 0.5
    const moved = moveDivider(layout, snapshot, 450);
    assert.equal(dividerOf(moved, snapshot.id).x, 450);
    assert.equal(moveDivider(moved, snapshot, 450), moved); // та же позиция — тот же объект
    assert.equal(moveDivider(moved, snapshot, 450.4), moved);
    const further = moveDivider(moved, snapshot, 700); // позиция, а не шаг от 450
    assert.equal(dividerOf(further, snapshot.id).x, 700);
    const back = moveDivider(further, snapshot, snapshot.x);
    assert.deepEqual(panes(arrange(back, size)), panes(arrange(layout, size)));
    assert.deepEqual(shape(back), ['right', 0.5, 1, 2]); // не округлённые 600/1199
    // При ширине 2400 доля 600/1199 дала бы 1201, половина даёт 1200.
    assert.equal(dividerOf(back, snapshot.id, { width: 2400, height: 800 }).x, 1200);
  });

  it('если базой жеста служит исходная раскладка, возврат к началу даёт ту же раскладку', () => {
    const layout = splitPane(singlePane(1), 1, 2, 'right');
    const snapshot = dividerOf(layout, splitAt(layout).id);
    assert.notEqual(moveDivider(layout, snapshot, 450), layout);
    assert.equal(moveDivider(layout, snapshot, snapshot.x), layout);
  });
});
