// Автотесты клавиатурной навигации по панелям. Только публичная функция neighbor:
// выбор соседа в направлении стрелки по прямоугольникам arrange().
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { neighbor } from './paneNavigation.ts';
import { arrange, moveDivider, singlePane, splitPane } from './splitLayout.ts';
import type { Layout, Rect } from './splitLayout.ts';

type Size = { width: number; height: number };
const size: Size = { width: 1200, height: 800 };
const large: Size = { width: 1600, height: 900 };
// Ожидания задаются в порядке [влево, вправо, вверх, вниз].
const arrows = ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'];
type Neighbors = [left: number | undefined, right: number | undefined,
  up: number | undefined, down: number | undefined];

// 1 | (2 над (3 | 4)) — четыре панели, оба направления, разные размеры.
function four(): Layout {
  const column = splitPane(splitPane(singlePane(1), 1, 2, 'right'), 2, 3, 'down');
  return splitPane(column, 3, 4, 'right');
}

// 3 над (1 | 2) — T.
function stacked(): Layout {
  return splitPane(splitPane(singlePane(3), 3, 1, 'down'), 1, 2, 'right');
}

// (1 | 3) над (2 | 4) — сетка 2×2.
function grid(): Layout {
  return splitPane(splitPane(splitPane(singlePane(1), 1, 2, 'down'), 1, 3, 'right'), 2, 4, 'right');
}

// 1 | ((2 над 3) | 4) — 4 перекрывается с 1 на всю высоту, но стоит дальше 2 и 3.
function behind(): Layout {
  return splitPane(splitPane(splitPane(singlePane(1), 1, 2, 'right'), 2, 4, 'right'), 2, 3, 'down');
}

function splitAt(layout: Layout, ...path: Array<'first' | 'second'>) {
  let node = layout;
  for (const step of path) {
    assert.ok(node.kind === 'split', 'ожидался разделитель');
    node = node[step];
  }
  assert.ok(node.kind === 'split', 'ожидался разделитель');
  return node;
}

// Сдвинуть границу ветви по пути. Пределы зависят от области: для large её указывают явно.
function drag(layout: Layout, path: Array<'first' | 'second'>, position: number, viewport: Size = size): Layout {
  const divider = arrange(layout, viewport).dividers.find(d => d.id === splitAt(layout, ...path).id);
  assert.ok(divider, 'разделитель есть в раскладке');
  return moveDivider(layout, divider, position);
}

const panes = (layout: Layout, viewport: Size = size) => arrange(layout, viewport).panes;
const rects = (p: ReadonlyMap<number, Rect>) => Object.fromEntries(p);

// Любая запись во входной прямоугольник превращается в TypeError.
function deepFreeze<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    for (const key of Reflect.ownKeys(value)) {
      deepFreeze((value as Record<PropertyKey, unknown>)[key]);
    }
    Object.freeze(value);
  }
  return value;
}

function assertNeighbors(p: ReadonlyMap<number, Rect>, from: number, expected: Neighbors) {
  arrows.forEach((key, i) => assert.equal(neighbor(p, from, key), expected[i], `панель ${from}, ${key}`));
}

describe('neighbor: сосед в направлении стрелки', () => {
  it('пара: сосед в одну сторону, в остальных — undefined', () => {
    const right = panes(splitPane(singlePane(1), 1, 2, 'right'));
    assertNeighbors(right, 1, [undefined, 2, undefined, undefined]);
    assertNeighbors(right, 2, [1, undefined, undefined, undefined]);
    const down = panes(splitPane(singlePane(1), 1, 2, 'down'));
    assertNeighbors(down, 1, [undefined, undefined, undefined, 2]);
    assertNeighbors(down, 2, [undefined, undefined, 1, undefined]);
  });

  it('неравные вложенные размеры: 1 | (2 над (3 | 4))', () => {
    const p = panes(four(), large);
    assert.deepEqual(rects(p), {
      1: { x: 0, y: 0, width: 800, height: 900 },
      2: { x: 801, y: 0, width: 799, height: 450 },
      3: { x: 801, y: 451, width: 399, height: 449 },
      4: { x: 1201, y: 451, width: 399, height: 449 }
    });
    // Вправо от 1 смежны 2 и 3 (4 дальше): у 2 перекрытие больше.
    assertNeighbors(p, 1, [undefined, 2, undefined, undefined]);
    // Вниз от 2 панели 3 и 4 одинаковы — первая по порядку Map.
    assertNeighbors(p, 2, [1, undefined, undefined, 3]);
    assertNeighbors(p, 3, [1, 4, 2, undefined]);
    // Влево от 4 смежная 3, а не 1 за ней.
    assertNeighbors(p, 4, [3, undefined, 2, undefined]);
    // В узкой области внешняя граница уступила место минимумам — результат тот же.
    assertNeighbors(panes(four()), 1, [undefined, 2, undefined, undefined]);
    assertNeighbors(panes(four()), 2, [1, undefined, undefined, 3]);
  });

  it('на одной границе побеждает большее перекрытие', () => {
    // Средняя граница вверху: 2 низкая, 3 и 4 высокие.
    const short = panes(drag(four(), ['second'], 180, large), large);
    assert.deepEqual([rects(short)[2].height, rects(short)[3].height], [180, 719]);
    assert.equal(neighbor(short, 1, 'ArrowRight'), 3);
    assert.equal(neighbor(short, 2, 'ArrowDown'), 3);
    // Внутренняя граница влево: 4 шире 3.
    const wide = panes(drag(four(), ['second', 'second'], 1101, large), large);
    assert.deepEqual([rects(wide)[3].width, rects(wide)[4].width], [300, 498]);
    assert.equal(neighbor(wide, 2, 'ArrowDown'), 4);
    // Вправо: 3 шире 4.
    const narrow = panes(drag(four(), ['second', 'second'], 1299, large), large);
    assert.deepEqual([rects(narrow)[3].width, rects(narrow)[4].width], [498, 300]);
    assert.equal(neighbor(narrow, 2, 'ArrowDown'), 3);
    assert.equal(neighbor(narrow, 3, 'ArrowRight'), 4);
    assert.equal(neighbor(narrow, 4, 'ArrowLeft'), 3);
  });

  it('T: 3 над (1 | 2)', () => {
    const p = panes(stacked());
    assert.deepEqual(rects(p), {
      3: { x: 0, y: 0, width: 1200, height: 400 },
      1: { x: 0, y: 401, width: 600, height: 399 },
      2: { x: 601, y: 401, width: 599, height: 399 }
    });
    assertNeighbors(p, 3, [undefined, undefined, undefined, 1]);
    assertNeighbors(p, 1, [undefined, 2, 3, undefined]);
    assertNeighbors(p, 2, [1, undefined, 3, undefined]);
    // Граница ушла влево: 2 шире — из 3 вниз попадаем в 2.
    const moved = panes(drag(stacked(), ['second'], 300));
    assert.deepEqual([rects(moved)[1].width, rects(moved)[2].width], [300, 899]);
    assert.equal(neighbor(moved, 3, 'ArrowDown'), 2);
    assertNeighbors(moved, 2, [1, undefined, 3, undefined]);
  });

  it('сетка 2×2: сосед только по горизонтали или вертикали, без wrap', () => {
    const p = panes(grid());
    assert.deepEqual(rects(p), {
      1: { x: 0, y: 0, width: 600, height: 400 },
      3: { x: 601, y: 0, width: 599, height: 400 },
      2: { x: 0, y: 401, width: 600, height: 399 },
      4: { x: 601, y: 401, width: 599, height: 399 }
    });
    assertNeighbors(p, 1, [undefined, 3, undefined, 2]); // не 4 по диагонали
    assertNeighbors(p, 3, [1, undefined, undefined, 4]); // не 2 по диагонали
    assertNeighbors(p, 2, [undefined, 4, 1, undefined]);
    assertNeighbors(p, 4, [2, undefined, 3, undefined]);
  });

  it('сдвинутая сетка: панель по диагонали не подходит', () => {
    // 1 широкая, 3 узкая; 2 узкая, 4 широкая.
    const p = panes(drag(drag(grid(), ['first'], 899), ['second'], 300));
    assert.deepEqual(rects(p), {
      1: { x: 0, y: 0, width: 899, height: 400 },
      3: { x: 900, y: 0, width: 300, height: 400 },
      2: { x: 0, y: 401, width: 300, height: 399 },
      4: { x: 301, y: 401, width: 899, height: 399 }
    });
    // Из 1 вниз годятся 2 и 4: у 4 перекрытие больше.
    assertNeighbors(p, 1, [undefined, 3, undefined, 4]);
    assertNeighbors(p, 3, [1, undefined, undefined, 4]); // 2 — по диагонали от 3
    assertNeighbors(p, 2, [undefined, 4, 1, undefined]); // 3 — по диагонали от 2
    assertNeighbors(p, 4, [2, undefined, 1, undefined]);
  });

  it('равное перекрытие: побеждает панель ближе к центру исходной, а не первая в Map', () => {
    // 3 = [599, 1200]; внизу 2 = [0, 899] и 4 = [900, 1200] перекрываются с 3 по 300.
    const p = panes(drag(drag(grid(), ['first'], 598), ['second'], 899));
    assert.deepEqual([...p.keys()], [1, 3, 2, 4]);
    assert.deepEqual([rects(p)[3].x, rects(p)[2].width, rects(p)[4].x], [599, 899, 900]);
    assert.equal(neighbor(p, 3, 'ArrowDown'), 4);
    // 3 = [301, 1200]: 2 перекрывается на 450, 4 — на 448, зато центр 4 ближе.
    const q = panes(drag(drag(grid(), ['first'], 300), ['second'], 751));
    assert.deepEqual([rects(q)[3].x, rects(q)[2].width, rects(q)[4].x], [301, 751, 752]);
    assert.equal(neighbor(q, 3, 'ArrowDown'), 2);
  });

  it('полное равенство: первая по порядку Map', () => {
    // Симметричная T: под 3 панели 1 и 2 одинаковы.
    const p = panes(stacked(), { width: 1201, height: 800 });
    assert.deepEqual([rects(p)[1].width, rects(p)[2].width], [600, 600]);
    assert.equal(neighbor(p, 3, 'ArrowDown'), 1);
    assert.deepEqual([...new Map([...p].reverse()).keys()], [2, 1, 3]);
    assert.equal(neighbor(new Map([...p].reverse()), 3, 'ArrowDown'), 2);
    // Чётная высота: у 2, 3 и 4 одинаковые размеры, поэтому от 1 вправо равны 2 и 3
    // (4 дальше), а от 2 вниз равны 3 и 4.
    const q = panes(four(), { width: 1600, height: 901 });
    assert.deepEqual([1, 2, 3, 4].map(id => rects(q)[id].height), [901, 450, 450, 450]);
    assert.deepEqual([...new Map([...q].reverse()).keys()], [4, 3, 2, 1]);
    assert.equal(neighbor(q, 1, 'ArrowRight'), 2);
    assert.equal(neighbor(new Map([...q].reverse()), 1, 'ArrowRight'), 3);
    assert.equal(neighbor(q, 2, 'ArrowDown'), 3);
    assert.equal(neighbor(new Map([...q].reverse()), 2, 'ArrowDown'), 4);
  });

  it('не перескакивает через соседа к дальней панели', () => {
    // 1 | ((2 над 3) | 4): 4 перекрывается с 1 на всю высоту, но дальше 2 и 3.
    const p = panes(behind());
    assert.deepEqual(rects(p), {
      1: { x: 0, y: 0, width: 598, height: 800 },
      2: { x: 599, y: 0, width: 300, height: 400 },
      3: { x: 599, y: 401, width: 300, height: 399 },
      4: { x: 900, y: 0, width: 300, height: 800 }
    });
    assertNeighbors(p, 1, [undefined, 2, undefined, undefined]);
    assertNeighbors(p, 4, [2, undefined, undefined, undefined]);
    assertNeighbors(p, 2, [1, 4, undefined, 3]);
    assertNeighbors(p, 3, [1, 4, 2, undefined]);
    // 1 | (2 | 3): 3 за 2.
    const row = panes(splitPane(splitPane(singlePane(1), 1, 2, 'right'), 2, 3, 'right'));
    assert.deepEqual([rects(row)[2].x, rects(row)[3].x], [599, 900]);
    assert.equal(neighbor(row, 1, 'ArrowRight'), 2);
    assert.equal(neighbor(row, 3, 'ArrowLeft'), 2);
  });

  it('только диагональные панели — соседей нет; вплотную без зазора — соседи', () => {
    const r = (x: number, y: number): Rect => ({ x, y, width: 300, height: 180 });
    const diagonal = new Map([[1, r(0, 0)], [2, r(301, 181)]]);
    assertNeighbors(diagonal, 1, [undefined, undefined, undefined, undefined]);
    assertNeighbors(diagonal, 2, [undefined, undefined, undefined, undefined]);
    const touching = new Map([[1, r(0, 0)], [2, r(300, 0)]]);
    assert.equal(neighbor(touching, 1, 'ArrowRight'), 2);
    assert.equal(neighbor(touching, 2, 'ArrowLeft'), 1);
  });

  it('неподходящие клавиши не выбирают соседа, даже когда он есть', () => {
    const p = panes(splitPane(singlePane(1), 1, 2, 'right'));
    const keys = ['', 'left', 'Left', 'arrowleft', 'ARROWLEFT', 'ArrowLeft ', ' ArrowLeft', 'Enter', 'Tab',
      'Escape', 'a', '0', 'constructor', 'toString', '__proto__', 'hasOwnProperty'];
    for (const key of keys) {
      assert.equal(neighbor(p, 1, key), undefined, `ключ ${JSON.stringify(key)}`);
      assert.equal(neighbor(p, 2, key), undefined, `ключ ${JSON.stringify(key)}`);
    }
    assert.equal(neighbor(p, 1, 'ArrowRight'), 2);
  });

  it('нет текущей панели или соседа: undefined без wrap', () => {
    const p = panes(grid());
    for (const key of arrows) {
      assert.equal(neighbor(p, 99, key), undefined, `чужая панель, ${key}`);
      assert.equal(neighbor(new Map(), 1, key), undefined, `пустая раскладка, ${key}`);
    }
    // Развёрнута одна панель — в раскладке только она.
    const solo = arrange(grid(), size, 3).panes;
    assert.deepEqual([...solo.keys()], [3]);
    assertNeighbors(solo, 3, [undefined, undefined, undefined, undefined]);
    assertNeighbors(panes(singlePane(7)), 7, [undefined, undefined, undefined, undefined]);
  });

  it('только читает раскладку', () => {
    const p = panes(four());
    for (const r of p.values()) deepFreeze(r);
    const before = [...p];
    for (const id of p.keys()) for (const key of [...arrows, 'Enter', 'constructor']) neighbor(p, id, key);
    assert.deepEqual([...p], before);
  });
});
