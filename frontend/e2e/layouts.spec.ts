import { expect, test } from '@playwright/test';
import { startApp } from './terminal';

test('открытие раскладки добавляет формы рядом с живыми терминалами и не запускает SSH', async ({ page }) => {
  const items: Record<string, unknown>[] = [];
  const streams = await startApp(page, { withProfile: true, collectionRequest(req) {
    if (req.kind !== 'layouts') throw new Error('Неизвестная коллекция');
    if (req.action === 'save') {
      items.splice(0, items.length, { id: 1, name: req.name, layout: req.layout });
    }
    if (req.action === 'delete') items.length = 0;
    return { items };
  } });
  await page.getByTitle('Подключиться: tester@profile.test:22').click();
  await expect(page.getByText('SSH подключён')).toBeVisible();
  streams[0].socket.send(Buffer.from('\0original-connection'));
  await expect(page.getByText('original-connection')).toBeVisible();
  await page.getByRole('button', { name: 'Разделить вправо' }).click();
  await page.getByRole('textbox', { name: 'Сервер', exact: true }).fill('draft.test');
  const spaces = page.getByRole('button', { name: 'Рабочие пространства', exact: true });
  await spaces.click();
  const dialog = page.getByRole('dialog', { name: 'Рабочие пространства' });
  await dialog.getByRole('textbox').fill('Смена');
  await dialog.getByRole('button', { name: 'Сохранить раскладку' }).click();
  await expect(dialog.getByText('Смена', { exact: true })).toBeVisible();
  expect(items[0].layout).toEqual({ current: 0, tabs: [{ focused: 1, tree: {
    kind: 'split', direction: 'right', ratio: 0.5,
    first: { kind: 'pane', profileId: 1 }, second: { kind: 'pane', profileId: 0 }
  } }] });
  await dialog.getByRole('button', { name: 'Открыть' }).click();
  const hosts = page.getByRole('textbox', { name: 'Сервер', exact: true });
  await expect(hosts).toHaveCount(2);
  await expect(hosts.first()).toHaveValue('profile.test');
  await expect(hosts.last()).toHaveValue('');
  await expect(hosts.last()).toBeFocused();
  expect(streams).toHaveLength(1);
  expect(streams[0].closed).toBe(false);
  await page.keyboard.press('Control+PageUp');
  await expect(page.getByText('original-connection')).toBeVisible();
  await expect(hosts).toHaveValue('draft.test');
  await spaces.click();
  await dialog.getByRole('button', { name: 'Удалить пространство Смена' }).click();
  await dialog.getByRole('button', { name: 'Удалить' }).click();
  await expect(dialog.getByText('Сохранённых пространств пока нет.')).toBeVisible();
  expect(streams).toHaveLength(1);
});
