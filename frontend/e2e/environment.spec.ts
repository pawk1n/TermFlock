import { expect, test, type Page } from '@playwright/test';
import type { Profile } from '../src/library';
import { startApp } from './terminal';

const server = (page: Page, host: string) => page.getByTitle(`Подключиться: tester@${host}.test:22`);
const edit = (page: Page, host: string) => page.getByRole('button', { name: `Изменить сервер ${host}` });
const tabs = (page: Page) => page.getByRole('navigation', { name: 'Вкладки' });
const editor = (page: Page) => page.getByRole('dialog');
const environment = (page: Page) => editor(page).getByRole('combobox', { name: /Окружение/ });

function fixture() {
  const primary: Profile = { id: 1, name: 'web', host: 'web.test', user: 'tester', port: 22,
    auth: 'agent', folderId: 1, lastUsed: 0, favorite: false, keyPath: '', mfa: false };
  return {
    profiles: [primary, { ...primary, id: 2, name: 'api', host: 'api.test',
      environment: 'DEV', environmentColor: '#22c55e' }],
    folders: [{ id: 1, name: 'Сервис', environment: 'PROD', environmentColor: '#ef4444' }]
  };
}

test('вставка из буфера показывает унаследованную метку и адрес выбранного терминала', async ({ page }) => {
  const streams = await startApp(page, { library: fixture() });
  await server(page, 'web').click();
  const target = page.getByRole('textbox', { name: 'Terminal input' });
  await expect(target).toBeFocused();
  await target.evaluate(el => {
    const clipboardData = new DataTransfer();
    clipboardData.setData('text/plain', 'date\n');
    el.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  });
  const dialog = page.getByRole('dialog', { name: 'Проверка вставки' });
  await expect(dialog).toContainText('tester@web.test:22');
  await expect(dialog).toContainText('PROD');
  await page.keyboard.press('Control+Shift+E');
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Escape');
  expect(streams[0].input).toBe('');
  await expect(target).toBeFocused();
});

async function save(page: Page) {
  await editor(page).getByRole('button', { name: 'Сохранить' }).click();
  await expect(editor(page)).toBeHidden();
}

test('окружение вкладки следует за фокусом; правка папки не меняет собственную метку соседней панели', async ({ page }) => {
  const streams = await startApp(page, { library: fixture() });
  await expect(server(page, 'web')).toContainText('PROD');
  await server(page, 'web').click();
  const web = page.getByRole('region', { name: 'web' });
  await expect(web.getByText('SSH подключён')).toBeVisible();
  await server(page, 'api').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Подключиться справа' }).click();
  const api = page.getByRole('region', { name: 'api' });
  await expect(api.getByText('SSH подключён')).toBeVisible();
  await expect(web.getByText('PROD', { exact: true })).toBeVisible();
  await expect(api.getByText('DEV', { exact: true })).toBeVisible();
  await expect(tabs(page)).toContainText('DEV');
  await page.keyboard.press('Alt+ArrowLeft');
  await expect(tabs(page)).toContainText('PROD');
  await expect(tabs(page)).not.toContainText('DEV');
  streams[0].socket.send(Buffer.from('\0persisted-output'));
  await expect(web).toContainText('persisted-output');
  await page.getByRole('button', { name: 'Изменить папку Сервис' }).click();
  await editor(page).getByRole('button', { name: 'STAGE' }).click();
  await expect(environment(page)).toHaveValue('STAGE');
  await save(page);
  await expect(web).toContainText('STAGE');
  await expect(tabs(page)).toContainText('STAGE');
  await expect(api).toContainText('DEV');
  await expect(web).toContainText('persisted-output');
  expect(streams.map(s => s.closed)).toEqual([false, false]);
});

test('свой цвет и имя, явный отказ и возврат к наследованию после повторного открытия', async ({ page }) => {
  const library = fixture();
  await startApp(page, { library });
  await edit(page, 'web').click();
  await environment(page).selectOption({ label: 'Своя метка' });
  await editor(page).getByRole('textbox', { name: /метк/i }).fill('Облако');
  await editor(page).locator('input[type=color]').fill('#163a52');
  await save(page);
  await expect(server(page, 'web')).toContainText('Облако');
  expect(library.profiles[0].environmentColor?.toLowerCase()).toBe('#163a52');
  await page.reload();
  await expect(server(page, 'web')).toContainText('Облако');
  await edit(page, 'web').click();
  await expect(editor(page).locator('input[type=color]')).toHaveValue('#163a52');
  await environment(page).selectOption({ label: 'Без метки' });
  await save(page);
  expect(library.profiles[0].environmentDisabled).toBe(true);
  await expect(server(page, 'web')).not.toContainText(/PROD|Облако/);
  await edit(page, 'web').click();
  await environment(page).selectOption({ label: 'Из папки' });
  await save(page);
  await expect(server(page, 'web')).toContainText('PROD');
});

test('свой цвет стандартного имени не теряется и не подменяется палитрой', async ({ page }) => {
  await startApp(page, { library: fixture() });
  await edit(page, 'api').click();
  await expect(environment(page)).toHaveValue('custom');
  const color = editor(page).getByRole('textbox', { name: 'Цвет', exact: true });
  await expect(color).toHaveValue('#22c55e');
  await color.fill('red');
  await editor(page).getByRole('button', { name: 'Сохранить' }).click();
  await expect(editor(page).getByRole('alert')).toContainText('#RRGGBB');
  await color.fill('#777777');
  await save(page);
  await expect(server(page, 'api').getByText('DEV')).toHaveCSS('background-color', 'rgb(119, 119, 119)');
  await edit(page, 'api').click();
  await expect(color).toHaveValue('#777777');
  await editor(page).getByRole('button', { name: 'DEV' }).click();
  await save(page);
  await expect(server(page, 'api').getByText('DEV')).toHaveCSS('background-color', 'rgb(63, 174, 98)');
});

test('смена адреса профиля не присваивает открытому сеансу окружение другого сервера', async ({ page }) => {
  const streams = await startApp(page, { library: fixture() });
  await server(page, 'web').click();
  const pane = page.getByRole('region', { name: 'web' });
  await expect(pane.getByText('SSH подключён')).toBeVisible();
  await edit(page, 'web').click();
  await editor(page).getByRole('textbox', { name: 'Сервер', exact: true }).fill('new.test');
  await environment(page).selectOption({ label: 'LAB' });
  await save(page);
  await expect(server(page, 'new')).toContainText('LAB');
  await expect(pane).not.toContainText('LAB');
  await expect(tabs(page)).not.toContainText('LAB');
  await expect(pane).toContainText('tester@web.test:22');
  expect(streams.map(s => s.closed)).toEqual([false]);
});
