import { expect, test } from '@playwright/test';
import { connect, startApp } from './terminal';

test('смена темы сохраняет оба терминала, историю и состояние SFTP', async ({ page }) => {
  const streams = await startApp(page);
  const first = await connect(page, 'one.test');
  await first.getByRole('button', { name: 'SFTP', exact: true }).click();
  await page.getByRole('button', { name: 'Разделить вправо' }).click();
  const second = await connect(page, 'two.test');
  streams[0].socket.send(Buffer.from('\0first-line'));
  streams[1].socket.send(Buffer.from('\0second-line'));
  await expect(first).toContainText('first-line');
  await expect(second).toContainText('second-line');
  await page.getByRole('button', { name: 'Включить светлую тему' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  for (const pane of [first, second]) {
    await expect(pane.locator('.xterm-scrollable-element')).toHaveCSS('background-color', 'rgb(255, 255, 255)');
  }
  await expect(first).toContainText('first-line');
  await expect(second).toContainText('second-line');
  await expect(first.getByRole('region', { name: 'Файлы SFTP' })).toBeVisible();
  expect(streams.map(s => s.closed)).toEqual([false, false]);
  expect(streams[0].files.map(f => f.action)).toEqual(['list']);
  await page.reload();
  await page.getByRole('button', { name: 'Включить тёмную тему' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.reload();
  await expect(page.getByRole('button', { name: 'Включить светлую тему' })).toBeVisible();
});

test('в компактном окне переключение работает и без localStorage', async ({ page }) => {
  await page.setViewportSize({ width: 640, height: 480 });
  await page.addInitScript(() => Object.defineProperty(window, 'localStorage', {
    get() { throw new DOMException('Storage disabled', 'SecurityError'); }
  }));
  await startApp(page);
  await page.getByRole('button', { name: 'Включить светлую тему' }).click();
  await expect(page.getByRole('button', { name: 'Включить тёмную тему' })).toBeInViewport();
  await expect(page.getByRole('button', { name: 'Горячие клавиши' })).toBeInViewport();
});
