// Автотесты переноса панели между вкладками и закрытия вкладки целиком (этап 5/6).
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  activeTab, closePane, closeTab, createWorkspace, openTab, movePane, paneLimit, selectPane, splitActive,
  toggleMaximize, updatePane
} from './workspace.ts';
import type { Workspace } from './workspace.ts';
import { paneIds } from './splitLayout.ts';
import { blank, deepFreeze, live, paneList, profile, shape, tabList, valid } from './workspaceFixtures.ts';

// Две вкладки: [3 | пустая 4*] и [6], активна вторая.
function pair(): Workspace {
  return openTab(splitActive(openTab(createWorkspace(), profile(1)), 'right'), profile(2), true);
}

// Три вкладки по одной панели: [3], [5], [7*], активна последняя.
function trio(): Workspace {
  return openTab(openTab(openTab(createWorkspace(), profile(1)), profile(2)), profile(3));
}

describe('movePane', () => {
  it('в существующую вкладку: делит выбранную панель цели, цель активна, фокус на перенесённой', () => {
    const w = deepFreeze(pair());
    const x = valid(movePane(w, 3, 5));
    assert.deepEqual(shape(x.tabs[1].layout), ['right', 0.5, 6, 3]); // по умолчанию вправо
    assert.deepEqual([x.tabs[1].focused, x.tabs[1].maximized, x.current, x.seq], [3, false, 5, w.seq]);
    // Источник теряет панель; фокус не был на ней и остался.
    assert.deepEqual([shape(x.tabs[0].layout), x.tabs[0].focused], [4, 4]);
    assert.equal(x.panes, w.panes); // та же ссылка: порядок, объекты и состояние
    assert.equal(x.panes[0], w.panes[0]);
    assert.equal(updatePane(x, 3, live).panes[0].id, 3); // события по прежнему ID доходят
    assert.deepEqual(shape(valid(movePane(w, 3, 5, 'down')).tabs[1].layout), ['down', 0.5, 6, 3]);
  });

  it('даже пустая панель цели не затирается: перенос всегда делит', () => {
    const w = splitActive(pair(), 'right'); // вторая вкладка: [6 | пустая 7*]
    const empty = w.panes[3];
    const x = valid(movePane(w, 3, 5));
    // Делится выбранная панель цели — сама пустая 7: она остаётся первой ветвью.
    assert.deepEqual(shape(x.tabs[1].layout), ['right', 0.5, 6, ['right', 0.5, 7, 3]]);
    assert.equal(x.panes, w.panes);
    assert.equal(x.panes[3], empty);
    assert.equal(x.panes[3].empty, true);
    // Для сравнения: профиль занял бы пустую панель, заменив её новой.
    assert.deepEqual(paneList(openTab(w, profile(9))), [3, 4, 6, 8]);
  });

  it('источник без панелей закрывается, не создавая пустую вкладку; его панель остаётся в panes', () => {
    const w = trio();
    const x = valid(movePane(w, 3, 6));
    assert.deepEqual(tabList(x), [4, 6]);
    assert.deepEqual(shape(x.tabs[1].layout), ['right', 0.5, 7, 3]);
    assert.equal(x.current, 6);
    assert.equal(x.seq, w.seq);
    assert.equal(x.tabs[0], w.tabs[1]);
    assert.equal(x.panes, w.panes);
    assert.deepEqual(paneList(x), [3, 5, 7]);
    assert.deepEqual(paneList(closePane(w, 3)), [5, 7]); // закрытие вместо переноса убрало бы панель
    // Скрытая цель становится активной.
    const y = valid(movePane(pair(), 6, 1));
    assert.deepEqual([tabList(y), y.current], [[1], 1]);
    assert.deepEqual([shape(y.tabs[0].layout), y.tabs[0].focused], [['right', 0.5, 3, ['right', 0.5, 4, 6]], 6]);
  });

  it('null: новая вкладка сразу справа от источника; одиночная панель — отказ', () => {
    const w = pair(); // [3 | пустая 4*], [6]
    const x = valid(movePane(w, 4, null)); // сфокусированная панель источника
    assert.deepEqual(x.tabs.slice(0, 2), [
      { id: 1, layout: { kind: 'pane', id: 3 }, focused: 3, maximized: false },
      { id: 7, layout: { kind: 'pane', id: 4 }, focused: 4 }
    ]);
    assert.deepEqual(tabList(x), [1, 7, 5]);
    assert.equal(x.tabs[2], w.tabs[1]);
    assert.equal(x.current, 7);
    assert.equal(x.seq, w.seq + 1);
    assert.equal(x.panes, w.panes);
    // Не сфокусированная панель: фокус источника остаётся.
    const y = valid(movePane(w, 3, null));
    assert.deepEqual([shape(y.tabs[0].layout), y.tabs[0].focused], [4, 4]);
    assert.equal(movePane(w, 6, null), w); // в источнике одна панель
  });

  it('развёрнутая цель возвращается к обычному виду; развёрнутый источник — по правилам closePane', () => {
    const base = toggleMaximize(selectPane(pair(), 3), 3); // первая вкладка активна и развёрнута на 3
    assert.equal(base.tabs[0].maximized, true);
    const x = valid(movePane(base, 6, 1)); // из второй вкладки в развёрнутую первую
    assert.deepEqual(shape(x.tabs[0].layout), ['right', 0.5, ['right', 0.5, 3, 6], 4]);
    assert.deepEqual([x.tabs[0].focused, x.tabs[0].maximized, x.current, tabList(x)], [6, false, 1, [1]]);
    assert.equal(x.panes, base.panes);
    const y = valid(movePane(base, 3, 5)); // перенесена развёрнутая панель источника
    assert.deepEqual([shape(y.tabs[0].layout), y.tabs[0].focused, y.tabs[0].maximized], [4, 4, false]);
  });

  it('четыре панели в цели — отказ; общий лимит 50 панелей переносу не мешает', () => {
    const quad = splitActive(splitActive(splitActive(openTab(createWorkspace(), profile(1)), 'right'), 'down'), 'right');
    const w = openTab(quad, profile(9), true); // вторая вкладка с одной панелью
    assert.equal(paneIds(w.tabs[0].layout).length, 4);
    assert.equal(movePane(w, 8, 1), w);
    assert.equal(movePane(w, 8, 1, 'down'), w);
    let full = createWorkspace();
    for (let i = 1; i < paneLimit; i++) full = openTab(full, profile(i));
    full = openTab(full); // пятидесятая панель пустая, активна
    assert.equal(full.panes.length, paneLimit);
    assert.equal(splitActive(full, 'right'), full); // делению лимит мешает
    const first = paneList(full)[0];
    const x = valid(movePane(full, first, full.current));
    assert.equal(x.panes, full.panes);
    assert.deepEqual(shape(activeTab(x).layout), ['right', 0.5, activeTab(full).focused, first]);
    assert.deepEqual(tabList(x), tabList(full).slice(1)); // вкладка-источник закрылась
  });

  it('отказы возвращают исходное состояние по ссылке и ничего не меняют', () => {
    const w = deepFreeze(pair());
    assert.equal(movePane(w, 9999, 5), w); // панели нет
    assert.equal(movePane(w, 3, 1), w); // та же вкладка
    assert.equal(movePane(w, 6, 5), w); // та же вкладка, активная
    assert.equal(movePane(w, 3, 9999), w); // вкладки нет
    assert.equal(movePane(w, 3, 6), w); // ID панели вместо вкладки
    assert.equal(movePane(w, 6, null), w); // в источнике одна панель
    valid(w);
  });
});

describe('closeTab', () => {
  // [пустая 2 | 3*], [5], [7*], активна последняя.
  function three(): Workspace {
    return openTab(openTab(splitActive(createWorkspace(), 'right'), profile(2), true), profile(3));
  }

  it('закрывает вкладку со всеми панелями; следующая — соседка справа, за последней — слева', () => {
    const w = deepFreeze(three());
    assert.deepEqual([tabList(w), paneList(w)], [[1, 4, 6], [2, 3, 5, 7]]);
    const hidden = valid(closeTab(w, 1)); // скрытая вкладка с двумя панелями
    assert.deepEqual(tabList(hidden), [4, 6]);
    assert.deepEqual(paneList(hidden), [5, 7]);
    assert.deepEqual(hidden.panes, w.panes.slice(2)); // те же объекты
    assert.equal(hidden.current, w.current);
    assert.equal(hidden.seq, w.seq);
    assert.equal(updatePane(hidden, 2, live), hidden); // запоздалое событие по закрытой панели
    const last = valid(closeTab(w, 6));
    assert.deepEqual([tabList(last), last.current], [[1, 4], 4]);
    const first = valid(closeTab(selectPane(w, 3), 1)); // активная первая → правая соседка
    assert.deepEqual([tabList(first), first.current], [[4, 6], 4]);
    assert.equal(closeTab(w, 9999), w); // неизвестная вкладка
    valid(w);
  });

  it('последняя вкладка заменяется новой пустой — как при закрытии последней панели', () => {
    assert.deepEqual(closeTab(createWorkspace(), 1), {
      tabs: [{ id: 3, layout: { kind: 'pane', id: 4 }, focused: 4 }],
      panes: [{ id: 4, ...blank, initial: undefined }],
      current: 3, seq: 5
    });
    const x = valid(closeTab(deepFreeze(splitActive(createWorkspace(), 'right')), 1));
    assert.deepEqual(x.tabs, [{ id: 4, layout: { kind: 'pane', id: 5 }, focused: 5 }]);
    assert.deepEqual(x.panes, [{ id: 5, ...blank, initial: undefined }]);
  });
});
