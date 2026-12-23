import assert from 'node:assert/strict';
import { test } from 'node:test';
import { captureLayout, restoreLayout, type SavedLayout } from './savedLayouts.ts';
import { activeTab, createWorkspace, openTab, selectPane, splitActive, updatePane } from './workspace.ts';
import { deepFreeze, live, profile, valid } from './workspaceFixtures.ts';

const profiles = [profile(1), profile(2)];
const simple = captureLayout(createWorkspace(), []);

test('снимок хранит только геометрию, фокус и проверенные ID, не сеансы и черновики', () => {
  const first = updatePane(openTab(createWorkspace(), profiles[0]), 3, live);
  const pair = splitActive(first, 'down', profiles[1]);
  const changed = updatePane(pair, 4, { ...live, profileId: 2, address: 'ops@old:22', transferring: true });
  const original = deepFreeze(selectPane(openTab(changed), 3));
  const saved = captureLayout(original, profiles);
  assert.deepEqual(saved, { current: 0, tabs: [
    { focused: 0, tree: { kind: 'split', direction: 'down', ratio: .5,
      first: { kind: 'pane', profileId: 1 }, second: { kind: 'pane', profileId: 0 } } },
    { focused: 0, tree: { kind: 'pane', profileId: 0 } }
  ] });
  const restored = valid(restoreLayout(original, saved, profiles));
  assert.equal(restored.panes[1], original.panes[1]);
  assert.equal(restored.tabs[0], original.tabs[0]);
  assert.equal(restored.current, restored.tabs[2].id);
  assert.equal(activeTab(restored).focused, restored.panes[3].id);
  assert.deepEqual(restored.panes[3].initial, profiles[0]);
  assert.ok(restored.panes.slice(3).every(p => p.manual && !p.transferring && p.status === 'idle'));
  assert.equal(restoreLayout(original, saved, []).panes[3].initial, undefined);
});

test('раскладка восстанавливает вложенные пропорции и создаёт независимые разделители', () => {
  const leaf = { kind: 'pane' as const, profileId: 0 };
  const saved: SavedLayout = { current: 0, tabs: [{ focused: 2, tree: {
    kind: 'split', ratio: .3, direction: 'right', first: leaf,
    second: { kind: 'split', ratio: .65, direction: 'down', first: leaf, second: leaf }
  } }] };
  const one = valid(restoreLayout(createWorkspace(), saved, []));
  const two = valid(restoreLayout(one, saved, []));
  assert.notEqual(activeTab(one).layout.id, activeTab(two).layout.id);
  assert.deepEqual(captureLayout(two, []).tabs[2], saved.tabs[0]);
});

test('невалидные раскладки и превышение лимита отклоняются целиком', () => {
  const original = deepFreeze(createWorkspace());
  for (const bad of [{}, { tabs: [], current: 0 }, { ...simple, current: 1 },
    { current: 0, tabs: [{ ...simple.tabs[0], focused: -1 }] },
    { current: 0, tabs: [{ focused: 0, tree: { kind: 'pane', profileId: -1 } }] },
    { current: 0, tabs: [{ focused: 0, tree: { kind: 'split', direction: 'right', ratio: 1 } }] }]) {
    assert.throws(() => restoreLayout(original, bad as SavedLayout, []), /раскладку/);
  }
  const repeated = (count: number) => ({ current: 0, tabs: Array(count).fill(simple.tabs[0]) });
  assert.equal(valid(restoreLayout(original, repeated(49), [])).panes.length, 50);
  assert.throws(() => restoreLayout(original, repeated(50), []), /50/);
});
