// Автотесты модели рабочей области: вкладки, панели, фокус, лимиты, DnD.
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  activeTab, closePane, createWorkspace, moveTab, openTab, paneLimit, resizeSplit, selectPane,
  splitActive, toggleMaximize, updatePane
} from './workspace.ts';
import type { Pane, Workspace } from './workspace.ts';
import { arrange, maxPanes, moveDivider, paneIds } from './splitLayout.ts';
import type { Layout } from './splitLayout.ts';
import { blank, deepFreeze, live, paneList, profile, shape, tabList, valid } from './workspaceFixtures.ts';

// Состояние панели без ID и initial.
const stateOf = ({ id, initial, ...state }: Pane) => state;

function asSplit(layout: Layout) {
  assert.ok(layout.kind === 'split', 'ожидался разделитель');
  return layout;
}

// Вкладка с четырьмя панелями A | (B над (C | D)); фокус на последней, пустой D.
function quad(): Workspace {
  let w = splitActive(openTab(createWorkspace(), profile(1)), 'right');
  w = splitActive(w, 'down', profile(2));
  return splitActive(w, 'right');
}

describe('createWorkspace', () => {
  it('одна вкладка с одной пустой панелью; ID вкладки и панели различны', () => {
    const w = valid(createWorkspace());
    assert.deepEqual(w, {
      tabs: [{ id: 1, layout: { kind: 'pane', id: 2 }, focused: 2 }],
      panes: [{ id: 2, ...blank, initial: undefined }],
      current: 1, seq: 3
    });
    assert.equal(activeTab(w), w.tabs[0]);
  });
});

describe('openTab', () => {
  it('без профиля добавляет пустую вкладку в конец и делает её активной', () => {
    const first = createWorkspace();
    const w = valid(openTab(first));
    assert.deepEqual(tabList(w), [1, 3]);
    assert.equal(w.current, 3);
    assert.deepEqual(activeTab(w), { id: 3, layout: { kind: 'pane', id: 4 }, focused: 4 });
    assert.deepEqual(w.panes[1], { id: 4, ...blank, initial: undefined });
    assert.equal(w.tabs[0], first.tabs[0]);
    assert.equal(w.panes[0], first.panes[0]);
  });

  it('профиль заменяет пустую сфокусированную панель новой с другим ID; вкладка та же', () => {
    const w = valid(openTab(createWorkspace(), profile(7)));
    assert.deepEqual(tabList(w), [1]);
    assert.equal(w.current, 1);
    assert.deepEqual(activeTab(w), { id: 1, layout: { kind: 'pane', id: 3 }, focused: 3 });
    assert.deepEqual(w.panes, [{ id: 3, ...blank, initial: profile(7), title: 'Сервер 7', empty: false }]);
  });

  it('новая вкладка, если сфокусированная панель занята, профиля нет или fresh', () => {
    const base = openTab(createWorkspace(), profile(1));
    const busy = valid(openTab(base, profile(2)));
    assert.deepEqual(tabList(busy), [1, 4]);
    assert.equal(busy.current, 4);
    assert.equal(busy.tabs[0], base.tabs[0]);
    const fresh = valid(openTab(createWorkspace(), profile(2), true));
    assert.deepEqual(tabList(fresh), [1, 3]);
    assert.deepEqual(paneList(fresh), [2, 4]);
    assert.deepEqual(fresh.panes[0], createWorkspace().panes[0]); // пустая панель осталась
    assert.equal(fresh.current, 3);
  });

  it('замена сохраняет место вкладки, соседей, пропорции и разделители', () => {
    let w = splitActive(openTab(createWorkspace(), profile(1)), 'right'); // [live | пустая*]
    const divider = arrange(w.tabs[0].layout, { width: 1200, height: 800 }).dividers[0];
    w = resizeSplit(w, divider, 400);
    const layout = activeTab(w).layout;
    w = openTab(w, profile(2), true); // вторая вкладка активна
    const [livePane, emptyPane] = w.panes;
    const [first, second] = w.tabs;
    const before = selectPane(w, emptyPane.id); // первая вкладка активна, фокус на пустой панели
    const after = valid(openTab(before, profile(9)));
    const split = asSplit(after.tabs[0].layout);
    const created = after.panes[after.panes.length - 1];
    assert.deepEqual(tabList(after), tabList(before));
    assert.equal(after.tabs[1], second);
    assert.equal(after.current, first.id);
    assert.equal(split.id, asSplit(layout).id);
    assert.equal(split.ratio, asSplit(layout).ratio);
    assert.equal(split.first, asSplit(layout).first);
    assert.deepEqual(shape(split), ['right', 400 / 1199, livePane.id, created.id]);
    assert.equal(activeTab(after).focused, created.id);
    // Соседние панели — те же объекты, новая пришла в конец.
    assert.deepEqual(after.panes.slice(0, -1), w.panes.filter(p => p !== emptyPane));
    assert.deepEqual(created,
      { id: created.id, ...blank, initial: profile(9), title: 'Сервер 9', empty: false });
    assert.ok(created.id > emptyPane.id);
    assert.ok(!paneList(after).includes(emptyPane.id));
  });

  it('на лимите 50 панелей новая вкладка и деление отказываются, а замена работает', () => {
    assert.equal(paneLimit, 50);
    let w = createWorkspace();
    for (let i = 1; i < paneLimit; i++) w = openTab(w, profile(i));
    w = valid(openTab(w)); // пятидесятая панель пустая и сфокусирована
    assert.equal(w.panes.length, paneLimit);
    assert.equal(openTab(w), w);
    assert.equal(openTab(w, profile(99), true), w);
    assert.equal(splitActive(w, 'right'), w);
    const reused = valid(openTab(w, profile(99)));
    const created = reused.panes[reused.panes.length - 1];
    assert.equal(reused.panes.length, paneLimit);
    assert.deepEqual(tabList(reused), tabList(w));
    assert.equal(reused.current, w.current);
    assert.deepEqual(created,
      { id: created.id, ...blank, initial: profile(99), title: 'Сервер 99', empty: false });
    // Освободившаяся панель снова доступна для вкладки или деления.
    const freed = closePane(reused, paneList(reused)[0]);
    assert.notEqual(openTab(freed), freed);
    const split = valid(splitActive(freed, 'down'));
    assert.equal(split.panes.length, paneLimit);
    assert.equal(openTab(split), split);
  });
});

describe('selectPane', () => {
  it('фокус помнится на каждую вкладку; скрытая вкладка активируется; panes не меняются', () => {
    let w = openTab(openTab(createWorkspace(), profile(1)), profile(2));
    w = splitActive(w, 'down', profile(3)); // вторая вкладка: верх над низом*, фокус на нижней
    const [first, top, bottom] = paneList(w);
    const [left, right] = w.tabs;
    const a = selectPane(w, first); // панель скрытой первой вкладки
    assert.equal(a.current, left.id);
    assert.equal(activeTab(a).focused, first);
    assert.equal(a.tabs[1], right);
    assert.equal(a.panes, w.panes);
    const b = selectPane(a, bottom); // у второй вкладки фокус уже на этой панели: меняется только current
    assert.equal(b.current, right.id);
    assert.equal(b.tabs, a.tabs);
    assert.equal(activeTab(b).focused, bottom);
    const c = selectPane(b, top);
    assert.equal(activeTab(c).focused, top);
    assert.equal(selectPane(c, top), c); // уже сфокусирована и вкладка активна
    assert.equal(selectPane(c, 9999), c); // такой панели нет
    valid(c);
  });
});

describe('updatePane', () => {
  it('заменяет состояние, сохраняя ID и initial; вкладки и остальные панели — те же объекты', () => {
    const w = openTab(openTab(createWorkspace(), profile(1)), profile(2));
    const target = w.panes[0]; // скрытая панель первой вкладки
    const next = valid(updatePane(w, target.id, live));
    assert.deepEqual(next.panes[0], { ...target, ...live });
    assert.equal(next.panes[0].initial, target.initial);
    assert.equal(next.panes[1], w.panes[1]);
    assert.equal(next.tabs, w.tabs);
    assert.equal(next.current, w.current);
    assert.equal(updatePane(next, target.id, live), next); // то же состояние
    assert.equal(updatePane(w, target.id, stateOf(target)), w); // состояние не изменилось
    assert.equal(updatePane(w, 9999, live), w);
  });

  it('запоздалое обновление по закрытой или заменённой панели игнорируется', () => {
    const first = createWorkspace();
    const w = openTab(first, profile(1)); // пустая панель заменена
    assert.equal(updatePane(w, first.panes[0].id, live), w);
    const closed = closePane(w, w.panes[0].id);
    assert.equal(updatePane(closed, w.panes[0].id, live), closed);
  });
});

describe('closePane', () => {
  it('закрытие сфокусированной панели выбирает следующую по раскладке, за последней — предыдущую', () => {
    const w = quad();
    const [a, b, c, d] = paneList(w);
    const focused = (id: number) => activeTab(closePane(selectPane(w, id), id)).focused;
    assert.equal(focused(d), c); // последняя в раскладке → предыдущая
    assert.equal(focused(b), c);
    assert.equal(focused(a), b);
    assert.equal(focused(c), d);
    // Не сфокусированная: фокус остаётся, ветвь схлопывается, порядок панелей сохраняется.
    const x = valid(closePane(w, b));
    assert.equal(activeTab(x).focused, d);
    assert.deepEqual(shape(activeTab(x).layout), ['right', 0.5, a, ['right', 0.5, c, d]]);
    assert.deepEqual(paneList(x), [a, c, d]);
    assert.equal(x.panes[2], w.panes[3]);
    assert.equal(closePane(w, 9999), w);
  });

  it('закрытие панелей скрытой вкладки не меняет активную вкладку', () => {
    let w = splitActive(openTab(createWorkspace(), profile(1)), 'right');
    w = openTab(w, profile(2), true);
    const x = valid(closePane(w, paneIds(w.tabs[0].layout)[0])); // не сфокусированная панель скрытой вкладки
    assert.equal(x.current, w.current);
    assert.equal(x.tabs[1], w.tabs[1]);
    const y = valid(closePane(x, paneIds(x.tabs[0].layout)[0])); // последняя панель скрытой вкладки
    assert.equal(y.current, w.current);
    assert.deepEqual(y.tabs, [w.tabs[1]]);
    assert.deepEqual(paneList(y), paneList(w).slice(2));
  });

  it('закрытие последней панели вкладки закрывает её и активирует соседа справа, за последней — слева', () => {
    const w = openTab(openTab(openTab(createWorkspace(), profile(1)), profile(2)), profile(3));
    const [first, middle, last] = w.tabs;
    const only = paneIds(middle.layout)[0];
    const closeOnly = (x: Workspace) => closePane(x, paneIds(activeTab(x).layout)[0]);
    const a = valid(closeOnly(selectPane(w, only))); // средняя → правая соседка
    assert.deepEqual(a.tabs, [first, last]);
    assert.equal(a.current, last.id);
    assert.deepEqual(paneList(a), paneList(w).filter(id => id !== only));
    const b = valid(closeOnly(w)); // последняя → левая соседка
    assert.deepEqual(b.tabs, [first, middle]);
    assert.equal(b.current, middle.id);
    const c = valid(closeOnly(selectPane(w, paneIds(first.layout)[0]))); // первая → правая соседка
    assert.deepEqual(c.tabs, [middle, last]);
    assert.equal(c.current, middle.id);
  });

  it('последняя панель приложения заменяется новой пустой вкладкой с новыми ID', () => {
    const w = createWorkspace();
    assert.deepEqual(valid(closePane(w, w.panes[0].id)), {
      tabs: [{ id: 3, layout: { kind: 'pane', id: 4 }, focused: 4 }],
      panes: [{ id: 4, ...blank, initial: undefined }],
      current: 3, seq: 5
    });
    let y = splitActive(openTab(createWorkspace(), profile(1)), 'right');
    y = closePane(y, activeTab(y).focused); // осталась одна панель с профилем
    y = closePane(y, activeTab(y).focused); // и её закрыли
    assert.equal(y.tabs.length, 1);
    assert.deepEqual(stateOf(valid(y).panes[0]), blank);
    assert.equal(y.panes[0].initial, undefined);
    assert.ok(y.panes[0].id > 4 && y.tabs[0].id > 1);
  });
});

describe('moveTab', () => {
  it('dropIndex — промежуток между вкладками до перемещения; свои границы и недопустимое — без изменений', () => {
    // Четыре вкладки [A, B, C, D], активна последняя.
    let w = createWorkspace();
    for (const id of [1, 2, 3, 4]) w = openTab(w, profile(id));
    const [a, b, c, d] = w.tabs;
    const positions = (x: Workspace) => x.tabs.map(t => w.tabs.indexOf(t));
    assert.deepEqual(positions(moveTab(w, b.id, 4)), [0, 2, 3, 1]); // B в конец
    assert.deepEqual(positions(moveTab(w, d.id, 1)), [0, 3, 1, 2]); // D перед B
    assert.deepEqual(positions(moveTab(w, a.id, 2)), [1, 0, 2, 3]); // A после B
    assert.deepEqual(positions(moveTab(w, c.id, 0)), [2, 0, 1, 3]); // C в начало
    const moved = valid(moveTab(w, a.id, 4));
    assert.deepEqual(moved.tabs, [b, c, d, a]); // те же объекты
    assert.equal(moved.current, w.current);
    assert.equal(moved.panes, w.panes);
    assert.equal(moved.seq, w.seq);
    for (const index of [1, 2, -1, 5, 1.5, NaN]) {
      assert.equal(moveTab(w, b.id, index), w, `dropIndex ${index}`);
    }
    assert.equal(moveTab(w, 9999, 0), w);
  });
});

describe('splitActive', () => {
  it('делит сфокусированную панель активной вкладки; новая панель в конце panes и получает фокус', () => {
    const first = createWorkspace();
    const w = valid(splitActive(first, 'right'));
    assert.deepEqual(shape(activeTab(w).layout), ['right', 0.5, 2, 3]);
    assert.equal(activeTab(w).focused, 3);
    assert.equal(w.current, 1);
    assert.deepEqual(w.panes[1], { id: 3, ...blank, initial: undefined });
    assert.equal(w.panes[0], first.panes[0]);
    const x = valid(splitActive(w, 'down', profile(5))); // делится новая сфокусированная
    assert.deepEqual(shape(activeTab(x).layout), ['right', 0.5, 2, ['down', 0.5, 3, 4]]);
    assert.equal(activeTab(x).focused, 4);
    assert.deepEqual(x.panes[2], { id: 4, ...blank, initial: profile(5), title: 'Сервер 5', empty: false });
  });

  it('делит только активную вкладку; во вкладке не больше четырёх панелей', () => {
    const w = openTab(quad(), profile(3), true);
    const hidden = w.tabs[0];
    let x = valid(splitActive(w, 'right'));
    assert.equal(x.tabs[0], hidden);
    assert.equal(x.current, w.current);
    x = valid(splitActive(x, 'down'));
    x = valid(splitActive(x, 'right'));
    assert.equal(paneIds(activeTab(x).layout).length, maxPanes);
    assert.equal(splitActive(x, 'down'), x);
    assert.equal(splitActive(x, 'right', profile(9)), x);
    assert.equal(x.panes.length, 8);
  });
});

describe('режим просмотра вкладки', () => {
  const size = { width: 1600, height: 900 };
  it('разворачивание и смена вкладки сохраняют дерево, размеры и все сеансы', () => {
    const start = quad();
    const divider = arrange(activeTab(start).layout, size).dividers[0];
    const moved = valid(resizeSplit(start, divider, 500));
    assert.deepEqual(activeTab(moved).layout, moveDivider(activeTab(start).layout, divider, 500));
    const id = moved.panes[0].id;
    const zoom = valid(toggleMaximize(deepFreeze(moved), id));
    assert.equal(zoom.panes, start.panes);
    assert.equal(activeTab(zoom).focused, id);
    assert.equal(activeTab(zoom).maximized, true);
    assert.equal(resizeSplit(zoom, divider), zoom);
    const other = openTab(zoom);
    assert.equal(toggleMaximize(other, id), other);
    assert.equal(toggleMaximize(other, activeTab(other).focused), other);
    assert.equal(resizeSplit(other, divider, 600), other);
    const back = selectPane(other, id);
    assert.equal(activeTab(back).maximized, true);
    const restored = toggleMaximize(back, id);
    assert.equal(activeTab(restored).maximized, false);
    assert.equal(activeTab(restored).layout, activeTab(moved).layout);
    assert.deepEqual(activeTab(resizeSplit(restored, divider)).layout, activeTab(start).layout);
  });

  it('закрытие развёрнутой панели и новое разделение возвращают обычный вид', () => {
    const pair = splitActive(createWorkspace(), 'down');
    const id = activeTab(pair).focused;
    const zoom = toggleMaximize(pair, id);
    assert.equal(activeTab(valid(splitActive(zoom, 'right'))).maximized, false);
    const replaced = valid(openTab(zoom, profile(5)));
    assert.equal(activeTab(replaced).maximized, true);
    assert.notEqual(activeTab(replaced).focused, id);
    const rest = valid(closePane(replaced, activeTab(replaced).focused));
    assert.equal(activeTab(rest).maximized, false);
    assert.equal(rest.panes[0], pair.panes[0]);
  });
});

describe('инварианты', () => {
  it('операции не изменяют входное состояние, отказы возвращают его же', () => {
    const w = deepFreeze(quad());
    const [a, , , d] = paneList(w);
    openTab(w, profile(9)); // замена пустой сфокусированной
    openTab(w);
    openTab(w, profile(9), true);
    selectPane(w, a);
    selectPane(w, d);
    updatePane(w, a, live);
    closePane(w, a);
    closePane(w, d);
    splitActive(w, 'right'); // отказ: во вкладке уже четыре панели
    const two = deepFreeze(openTab(w, profile(9), true));
    moveTab(two, two.tabs[0].id, 2);
    const single = deepFreeze(openTab(createWorkspace(), profile(1)));
    closePane(single, paneList(single)[0]); // последняя панель приложения
    valid(w);
    valid(two);
    valid(single);
  });

  it('наполнение, переключение и закрытие до пустой вкладки сохраняют инварианты', () => {
    let w = valid(createWorkspace());
    w = valid(openTab(w, profile(1)));
    w = valid(splitActive(w, 'right'));
    w = valid(splitActive(w, 'down', profile(2)));
    w = valid(openTab(w, profile(3)));
    w = valid(splitActive(w, 'right'));
    w = valid(selectPane(w, paneList(w)[0]));
    w = valid(updatePane(w, paneList(w)[1], live));
    w = valid(moveTab(openTab(w), activeTab(w).id, 0));
    let closed = 0;
    while (w.panes.length > 1) {
      const oldest = paneList(w)[0];
      w = valid(closePane(w, oldest));
      assert.equal(updatePane(w, oldest, live), w); // запоздалое событие по закрытой панели
      closed++;
    }
    assert.equal(closed, 5);
    assert.equal(w.tabs.length, 1);
    w = valid(closePane(w, paneList(w)[0])); // последняя панель → новая пустая вкладка
    assert.equal(w.tabs.length, 1);
    assert.deepEqual(w.panes.map(stateOf), [blank]);
  });
});
