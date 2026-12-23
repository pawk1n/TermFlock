import { expect, test, type Locator } from '@playwright/test';
import { connect, startApp } from './terminal';

async function paste(pane: Locator, text: string) {
  return pane.getByRole('textbox', { name: 'Terminal input' }).evaluate((el, data) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData('text/plain', data);
    return el.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  }, text);
}

test('обычная вставка однократна, для многострочной обязательны адрес и подтверждение', async ({ page }) => {
  const streams = await startApp(page);
  const left = await connect(page, 'left.test');
  expect(await paste(left, 'date')).toBe(false);
  await expect.poll(() => streams[0].input).toBe('date');
  await page.getByRole('button', { name: 'Разделить вправо' }).click();
  const right = await connect(page, 'right.test');
  await paste(left, 'wrong');
  await paste(right, 'pwd\r\ndate\r\n');
  const dialog = page.getByRole('dialog', { name: 'Проверка вставки' });
  await expect(dialog).toContainText('tester@right.test:22');
  await expect(dialog.getByRole('button', { name: 'Отмена' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(right.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  expect(streams.map(s => s.input)).toEqual(['date', '']);
  await paste(right, 'pwd\n');
  await dialog.getByRole('button', { name: 'Убрать переносы в конце' }).click();
  await expect(dialog.getByRole('textbox')).toHaveValue('pwd');
  await dialog.getByRole('textbox').fill('echo ok');
  await dialog.getByRole('button', { name: 'Вставить', exact: true }).click();
  await expect.poll(() => streams.map(s => s.input)).toEqual(['date', 'echo ok']);
});

test('скрытые символы блокируют отправку до очистки, повторная проверка после редактирования', async ({ page }) => {
  const streams = await startApp(page);
  const pane = await connect(page, 'host.test');
  await paste(pane, 'p\u202ewd');
  const dialog = page.getByRole('dialog', { name: 'Проверка вставки' });
  const confirm = dialog.getByRole('button', { name: 'Вставить', exact: true });
  await expect(dialog).toContainText('U+202E');
  await expect(confirm).toBeDisabled();
  await dialog.getByRole('button', { name: 'Удалить скрытые символы' }).click();
  await expect(dialog.getByRole('textbox')).toHaveValue('pwd');
  await expect(confirm).toBeEnabled();
  await dialog.getByRole('textbox').fill('echo\u200b test');
  await expect(confirm).toBeDisabled();
  streams[0].socket.send(Buffer.from(JSON.stringify({ type: 'ended', code: 0 })));
  await expect(dialog).toHaveCount(0);
  expect(streams[0].input).toBe('');
});

test('xterm ставит рамки bracketed paste ровно один раз и сохраняет переносы', async ({ page }) => {
  const streams = await startApp(page);
  const pane = await connect(page, 'shell.test');
  streams[0].socket.send(Buffer.from('\0\x1b[?2004hready'));
  await expect(pane).toContainText('ready');
  await paste(pane, 'one\r\ntwo');
  await page.getByRole('button', { name: 'Вставить', exact: true }).click();
  await expect.poll(() => streams[0].input).toBe('\x1b[200~one\rtwo\x1b[201~');
});

test('большая вставка не обрезается и не прерывает SSH', async ({ page }) => {
  const streams = await startApp(page);
  const pane = await connect(page, 'shell.test');
  await paste(pane, 'ю'.repeat(530000));
  await expect(pane.getByRole('alert')).toContainText('1 МиБ');
  await page.keyboard.type('ok');
  await expect.poll(() => streams[0].input).toBe('ok');
  expect(streams[0].closed).toBe(false);
});
