import { expect, test } from '@playwright/test';
import { connect, startApp } from './terminal';

test('шаблон сохраняется без сеанса, аргументы не сохраняются, вставка адресная и без Enter', async ({ page }) => {
  const requests: Record<string, unknown>[] = [];
  let items: Record<string, unknown>[] = [];
  const streams = await startApp(page, { collectionRequest(req) {
    requests.push(req);
    if (req.action === 'save') items = [{ ...req, id: 1 }];
    return { items, savedId: 1 };
  } });
  const open = page.getByRole('button', { name: 'Менеджер команд' });
  const dialog = page.getByRole('dialog', { name: 'Менеджер команд' });
  const preview = dialog.getByRole('button', { name: 'Предпросмотр' });
  await open.click();
  await dialog.getByRole('button', { name: 'Новая команда' }).click();
  await dialog.getByLabel('Название').fill('Логи');
  await dialog.getByLabel('Папка', { exact: true }).fill('Поддержка');
  await dialog.getByLabel('Шаблон').fill('journalctl -u {{service}}');
  await dialog.getByRole('button', { name: 'Сохранить' }).click();
  await dialog.getByText('Логи', { exact: true }).click();
  await expect(preview).toBeDisabled();
  await page.keyboard.press('Escape');
  await connect(page, 'left.test');
  await page.getByRole('button', { name: 'Разделить вправо' }).click();
  await connect(page, 'right.test');
  await open.click();
  const search = dialog.getByLabel('Поиск по командам');
  await search.fill('ПОДДЕР');
  await expect(dialog.getByText('Логи', { exact: true })).toBeVisible();
  await search.press('Enter');
  const parameter = dialog.getByRole('textbox', { name: 'service' });
  await parameter.fill('invalid;date');
  await expect(preview).toBeDisabled();
  await parameter.fill('example-unit');
  await preview.click();
  const confirm = page.getByRole('dialog', { name: 'Проверка вставки' });
  await expect(confirm).toContainText('tester@right.test:22');
  await expect(confirm.getByRole('textbox')).toHaveValue('journalctl -u example-unit');
  expect(streams.map(s => s.input)).toEqual(['', '']);
  await confirm.getByRole('button', { name: 'Вставить', exact: true }).click();
  await expect.poll(() => streams.map(s => s.input)).toEqual(['', 'journalctl -u example-unit']);
  await open.click();
  await dialog.getByText('Логи', { exact: true }).click();
  await expect(parameter).toHaveValue('');
  expect(JSON.stringify(requests)).not.toContain('example-unit');
  expect(requests.filter(r => r.action === 'save')).toMatchObject([
    { kind: 'commands', name: 'Логи', folder: 'Поддержка', text: 'journalctl -u {{service}}' }
  ]);
});

test('SFTP: фильтр и копирование пути не отправляют запросов, переименование адресовано папке', async ({ page }) => {
  const copied: string[] = [];
  await page.exposeFunction('copyForTest', (text: string) => copied.push(text));
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: Reflect.get(window, 'copyForTest') }
  }));
  const streams = await startApp(page, { listing: () => ({ path: '/', entries:
    ['one.log', '.two.log', 'три.txt'].map(name => ({ name, kind: 'file', size: 12, mode: '', owner: '', mtime: 0 }))
  }) });
  const pane = await connect(page, 'file.test');
  await pane.getByRole('button', { name: 'SFTP', exact: true }).click();
  const files = pane.getByRole('region', { name: 'Файлы SFTP' });
  const filter = files.getByLabel('Фильтр по имени');
  await expect(files.getByTitle('три.txt')).toBeVisible();
  await filter.fill('.LOG');
  await expect(files.getByTitle('три.txt')).toBeHidden();
  await expect(files.getByTitle('.two.log')).toBeHidden();
  await files.getByLabel('Скрытые файлы').click();
  await expect(files.getByTitle('.two.log')).toBeVisible();
  await filter.press('Escape');
  const more = files.getByLabel('Действия: три.txt');
  await more.click();
  await page.getByRole('menuitem', { name: 'Копировать полный путь' }).click();
  await expect.poll(() => copied).toEqual(['/три.txt']);
  expect(streams[0].files.map(f => f.action)).toEqual(['list']);
  await more.click();
  await page.getByRole('menuitem', { name: 'Переименовать' }).click();
  const rename = page.getByRole('dialog', { name: 'Переименовать' });
  await rename.getByRole('textbox').fill('four.txt');
  await rename.getByRole('button', { name: 'Переименовать' }).click();
  await expect.poll(() => streams[0].files[1]).toMatchObject({
    action: 'rename', dir: '/', name: 'три.txt', newName: 'four.txt'
  });
  expect(streams[0].input).toBe('');
});

test('закладки SFTP привязаны к сохранённому профилю; переход только по клику', async ({ page }) => {
  let items: Record<string, unknown>[] = [];
  const requests: Record<string, unknown>[] = [];
  const streams = await startApp(page, { withProfile: true, collectionRequest(req) {
    requests.push(req);
    if (req.action === 'save') items = [{ id: 1, profileId: req.profileId, path: req.path }];
    if (req.action === 'delete') items = [];
    return { items };
  }, listing: dir => ({ path: dir || '/home/demo', entries: [] }) });
  await page.getByTitle('Подключиться: tester@profile.test:22').click();
  await page.getByRole('button', { name: 'SFTP', exact: true }).click();
  await page.setViewportSize({ width: 940, height: 600 });
  await page.getByRole('button', { name: 'Разделить вниз' }).click();
  const button = page.getByRole('button', { name: 'Закладки папок' });
  const popup = page.getByRole('dialog', { name: 'Закладки папок' });
  await button.click();
  await popup.getByRole('button', { name: 'Добавить папку' }).click();
  const go = popup.getByRole('button', { name: '/home/demo', exact: true });
  await expect(go).toBeVisible();
  await expect(go).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'На уровень выше' }).click();
  await button.click();
  await expect(go).toBeVisible();
  expect(streams[0].files.map(f => f.dir)).toEqual(['', '/home']);
  await go.click();
  await expect.poll(() => streams[0].files.map(f => f.dir)).toEqual(['', '/home', '/home/demo']);
  await button.click();
  await popup.getByRole('button', { name: 'Удалить закладку /home/demo' }).click();
  await popup.getByRole('button', { name: 'Удалить', exact: true }).click();
  await expect(popup).toContainText('Закладок пока нет');
  expect(requests.every(r => r.kind === 'bookmarks' && r.profileId === 1)).toBe(true);
  expect(streams[0].input).toBe('');
});
