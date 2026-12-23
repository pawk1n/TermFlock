import { expect, test } from '@playwright/test';
import { connect, startApp } from './terminal';

test('перестановка и переключение вкладок сохраняют терминал, поток и фоновый вывод', async ({ page }) => {
  const streams = await startApp(page);
  const first = await connect(page, 'one.test');
  const firstInput = first.getByRole('textbox', { name: 'Terminal input' });
  // Маркер на реальном DOM-узле исчезнет при пересоздании xterm.
  await firstInput.evaluate(el => el.setAttribute('data-original', 'yes'));
  await page.keyboard.type('one');
  await expect.poll(() => streams[0].input).toBe('one');
  await connect(page, 'two.test');
  const tabs = page.getByRole('navigation', { name: 'Вкладки' });
  const one = tabs.getByRole('button', { name: 'tester@one.test:22', exact: true });
  const two = tabs.getByRole('button', { name: 'tester@two.test:22', exact: true });
  await two.dragTo(one, { targetPosition: { x: 5, y: 10 } });
  await expect(tabs.getByRole('button').first()).toHaveText('tester@two.test:22');
  await expect(two).toHaveAttribute('aria-current', 'page');
  streams[0].socket.send(Buffer.from('\0background-output'));
  await expect.poll(() => streams[0].acks).toBeGreaterThan(0);
  await page.keyboard.type('two');
  await expect.poll(() => streams[1].input).toBe('two');
  await page.keyboard.press('Control+PageDown');
  await expect(firstInput).toBeFocused();
  await expect(firstInput).toHaveAttribute('data-original', 'yes');
  await expect(first).toContainText('background-output');
  await page.keyboard.type('!');
  await expect.poll(() => streams.map(s => s.input)).toEqual(['one!', 'two']);
  expect(streams.map(s => s.closed)).toEqual([false, false]);
});

test('закрытие фоновой вкладки не прерывает выбранный сеанс', async ({ page }) => {
  const streams = await startApp(page);
  await connect(page, 'one.test');
  await connect(page, 'two.test');
  const close = page.getByRole('button', { name: 'Закрыть: tester@one.test:22' });
  const dialog = page.getByRole('dialog', { name: 'Закрыть вкладку?' });
  await close.click();
  await expect(dialog).toContainText('tester@one.test:22');
  await dialog.getByRole('button', { name: 'Отмена' }).click();
  await expect(dialog).toBeHidden();
  expect(streams.map(s => s.closed)).toEqual([false, false]);
  await close.click();
  await dialog.getByRole('button', { name: 'Закрыть' }).click();
  await expect.poll(() => streams.map(s => s.closed)).toEqual([true, false]);
  await expect(page.getByRole('button', { name: 'Активные сеансы: 1' })).toBeVisible();
  await page.keyboard.press('Control+Shift+w');
  await expect(dialog).toContainText('tester@two.test:22');
  await dialog.getByRole('button', { name: 'Закрыть' }).click();
  await expect.poll(() => streams[1].closed).toBe(true);
  await expect(page.getByRole('heading', { name: 'Подключение по SSH' })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Сервер', exact: true })).toBeFocused();
});

test('замена пустой панели, дублирование и переподключение адресуются по ID панели', async ({ page }) => {
  const streams = await startApp(page);
  const tabs = page.getByRole('navigation', { name: 'Вкладки' });
  const titles = tabs.getByRole('button', { name: 'tester@one.test:22', exact: true });
  await connect(page, 'one.test');
  await expect(tabs.getByRole('group')).toHaveCount(1);
  await page.keyboard.press('Control+Shift+d');
  await expect(page.getByRole('button', { name: 'Активные сеансы: 2' })).toBeVisible();
  await expect(titles).toHaveCount(2);
  await expect(titles.last()).toHaveAttribute('aria-current', 'page');
  await page.getByRole('button', { name: 'Активные сеансы: 2' }).click();
  await page.getByRole('complementary').getByRole('button', { name: 'tester@one.test:22' }).first().click();
  await expect(titles.first()).toHaveAttribute('aria-current', 'page');
  await page.keyboard.type('original');
  await expect.poll(() => streams.map(s => s.input)).toEqual(['original', '']);
  await titles.last().click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Переподключиться' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Переподключиться' }).click();
  await expect.poll(() => streams.map(s => s.closed)).toEqual([false, true, false]);
  await expect(titles.last()).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  await page.keyboard.type('new');
  await expect.poll(() => streams.map(s => s.input)).toEqual(['original', '', 'new']);
});

test('две живые панели: смена размеров, фоновый вывод и восстановление без переподключений', async ({ page }) => {
  const streams = await startApp(page);
  const left = await connect(page, 'left.test');
  const leftInput = left.getByRole('textbox', { name: 'Terminal input' });
  await leftInput.evaluate(el => el.setAttribute('data-original', 'yes'));
  await page.getByRole('button', { name: 'Разделить вправо' }).click();
  const right = await connect(page, 'right.test');
  const rightInput = right.getByRole('textbox', { name: 'Terminal input' });
  await expect(left).toBeVisible();
  await expect(rightInput).toBeFocused();
  await page.keyboard.type('right');
  await left.locator('.xterm-screen').click();
  await expect(leftInput).toBeFocused();
  await page.keyboard.type('left');
  await expect.poll(() => streams.map(s => s.input)).toEqual(['left', 'right']);
  const cols = streams.map(s => s.cols);
  await page.setViewportSize({ width: 1580, height: 820 });
  await expect.poll(() => streams.every((s, i) => s.cols > cols[i])).toBe(true);
  const before = await left.boundingBox();
  await left.getByRole('button', { name: 'Развернуть панель' }).click();
  await expect(right).toBeHidden();
  await expect(page.getByRole('separator')).toHaveCount(0);
  await expect.poll(async () => (await left.boundingBox())!.width).toBeGreaterThan(before!.width);
  streams[1].socket.send(Buffer.from('\0hidden-output'));
  await expect.poll(() => streams[1].acks).toBeGreaterThan(0);
  await left.getByRole('button', { name: 'Восстановить раскладку' }).click();
  await expect(right).toContainText('hidden-output');
  await expect(leftInput).toHaveAttribute('data-original', 'yes');
  await expect.poll(() => left.boundingBox()).toEqual(before);
  expect(streams.map(s => s.closed)).toEqual([false, false]);
  await right.getByRole('button', { name: 'Закрыть панель' }).click();
  const dialog = page.getByRole('dialog', { name: 'Закрыть панель?' });
  await expect(dialog).toContainText('tester@right.test:22');
  await dialog.getByRole('button', { name: 'Закрыть' }).click();
  await expect.poll(() => streams.map(s => s.closed)).toEqual([false, true]);
  await expect(leftInput).toBeFocused();
});

test('навигация по раскладке не отправляет горячие клавиши в SSH', async ({ page }) => {
  const streams = await startApp(page);
  const a = await connect(page, 'a.test');
  const first = a.getByRole('textbox', { name: 'Terminal input' });
  await page.keyboard.press('Control+Shift+e');
  const b = await connect(page, 'b.test');
  await page.keyboard.press('Control+Shift+o');
  const c = await connect(page, 'c.test');
  await page.keyboard.press('Alt+ArrowUp');
  await expect(b.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  await page.keyboard.type('B');
  await page.keyboard.press('Alt+ArrowLeft');
  await expect(first).toBeFocused();
  await page.keyboard.press('Alt+ArrowLeft');
  await page.keyboard.type('A');
  await page.keyboard.press('Control+Shift+Enter');
  await expect(c).toBeHidden();
  await page.keyboard.press('Alt+ArrowRight');
  await page.keyboard.press('Alt+ArrowDown');
  await expect(c.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  await page.keyboard.press('Control+Shift+Enter');
  await page.keyboard.type('C');
  await expect.poll(() => streams.map(s => s.input)).toEqual(['A', 'B', 'C']);

  await page.keyboard.press('Control+Shift+w');
  const dialog = page.getByRole('dialog', { name: 'Закрыть панель?' });
  await expect(dialog).toContainText('tester@c.test:22');
  await page.keyboard.press('Control+Shift+e');
  await page.keyboard.press('Alt+ArrowUp');
  await page.keyboard.press('Escape');
  await expect(c.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  await expect(page.getByRole('separator')).toHaveCount(2);
  expect(streams.map(s => s.closed)).toEqual([false, false, false]);
});

test('невыбранная панель блокирует вставку и колесо в альтернативном экране, но отвечает на DSR', async ({ page }) => {
  const streams = await startApp(page);
  const a = await connect(page, 'a.test');
  await page.keyboard.press('Control+Shift+e');
  await connect(page, 'b.test');
  streams[0].socket.send(Buffer.from('\0\x1b[?1049h\x1b[5n'));
  await expect.poll(() => streams[0].input).toBe('\x1b[0n');
  await a.locator('.xterm-screen').dispatchEvent('wheel', { deltaY: 120 });
  await a.getByRole('textbox', { name: 'Terminal input' }).evaluate(el => {
    const data = new DataTransfer();
    data.setData('text/plain', 'wrong');
    el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true }));
  });
  streams[0].socket.send(Buffer.from('\0\x1b[5n'));
  await expect.poll(() => streams.map(s => s.input)).toEqual(['\x1b[0n\x1b[0n', '']);
});

test('в одиночной панели Alt+стрелка доходит до оболочки; ввод IME не разделяет вкладку', async ({ page }) => {
  const streams = await startApp(page);
  const a = await connect(page, 'keys.test');
  await page.keyboard.press('Alt+ArrowRight');
  await expect.poll(() => streams[0].input).not.toBe('');
  await a.getByRole('textbox', { name: 'Terminal input' }).dispatchEvent('keydown', {
    code: 'KeyE', key: 'Process', ctrlKey: true, shiftKey: true, isComposing: true
  });
  await page.keyboard.press('Control+Shift+e');
  await expect(page.getByRole('separator')).toHaveCount(1);
  await expect(page.getByRole('textbox', { name: 'Сервер', exact: true })).toBeFocused();
});

test('меню действует на указанный заголовок и учитывает лимит именно его вкладки', async ({ page }) => {
  await startApp(page);
  const a = await connect(page, 'a.test');
  await page.keyboard.press('Control+Shift+e');
  const b = await connect(page, 'b.test');
  await a.locator('.destination').click({ button: 'right' });
  await page.keyboard.press('Control+Shift+w');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.getByRole('menuitem', { name: 'Развернуть панель' }).click();
  await expect(b).toBeHidden();
  await a.locator('.destination').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Восстановить раскладку' }).click();
  await expect(b).toBeVisible();
  await page.keyboard.press('Control+Shift+t');
  const tab = page.getByRole('navigation').getByRole('group').first();
  await tab.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Разделить вниз' }).click();
  await expect(page.getByRole('separator')).toHaveCount(2);
  await expect.poll(async () => (await a.boundingBox())!.height).toBeLessThan((await b.boundingBox())!.height);
  await page.keyboard.press('Control+Shift+e');
  await page.keyboard.press('Control+Shift+o');
  await expect(page.getByRole('separator')).toHaveCount(3);
  await page.keyboard.press('Control+PageDown');
  await tab.click({ button: 'right' });
  await expect(page.getByRole('menuitem', { name: 'Разделить вниз' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'Разделить вниз' })).toBeEnabled();
});

test('профиль открывается рядом, события соседнего сеанса не отбирают фокус', async ({ page }) => {
  const streams = await startApp(page, { withProfile: true });
  const first = await connect(page, 'primary.test');
  const host = page.getByRole('button', { name: /Стенд.*profile.test/ }).first();
  await host.click({ button: 'right' });
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(page.getByRole('menuitem', { name: 'Подключиться справа' })).toBeFocused();
  await page.keyboard.press('Enter');
  const second = page.getByRole('region', { name: 'Стенд' });
  const input = second.getByRole('textbox', { name: 'Terminal input' });
  await expect(input).toBeFocused();
  streams[0].socket.send(Buffer.from(JSON.stringify({ type: 'ended', code: 0 })));
  await expect(first.getByRole('button', { name: /Подключиться снова/ })).toBeVisible();
  await expect(input).toBeFocused();
  await page.keyboard.type('ok');
  await expect.poll(() => streams[1].input).toBe('ok');
  expect(streams.map(s => s.closed)).toEqual([true, false]);
});

test('ожидающая подключения панель не принимает клавиши за соседний сеанс', async ({ page }) => {
  const streams = await startApp(page, { pendingHost: 'pending.test' });
  const a = await connect(page, 'live.test');
  await page.keyboard.press('Control+Shift+e');
  await page.keyboard.press('Control+k');
  const address = page.getByRole('textbox', { name: 'Адрес или название' });
  await address.fill('tester@pending.test');
  await address.press('Enter');
  await expect.poll(() => streams.length).toBe(2);
  await page.keyboard.type('ignored');
  await a.locator('.xterm-screen').click();
  streams[1].socket.send(Buffer.from(JSON.stringify({ type: 'challenge', questions: ['Подтверждение'], echo: [true] })));
  const prompt = page.getByRole('textbox', { name: 'Подтверждение' });
  await expect(prompt).toBeVisible();
  await expect(a.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  await page.keyboard.type('live');
  await prompt.click();
  await expect(prompt).toBeFocused();
  streams[0].socket.send(Buffer.from('\0\x1b[5n'));
  await expect.poll(() => streams.map(s => s.input)).toEqual(['live\x1b[0n', '']);
  await expect(prompt).toBeFocused();
});

test('ввод пути и модальный диалог SFTP не отправляют текст и сочетания в терминалы', async ({ page }) => {
  const streams = await startApp(page);
  const a = await connect(page, 'files.test');
  await page.keyboard.press('Control+Shift+e');
  await connect(page, 'other.test');
  await a.getByRole('button', { name: 'SFTP', exact: true }).click();
  await a.getByRole('button', { name: 'Ввести путь' }).click();
  const path = a.getByRole('textbox', { name: 'Путь на сервере' });
  await expect(path).toBeFocused();
  await page.keyboard.type('draft');
  await expect(path).toHaveValue('draft');
  await page.keyboard.press('Escape');
  await a.getByRole('button', { name: 'Новая папка' }).click();
  const dialog = a.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Control+Shift+e');
  await page.keyboard.press('Control+Shift+w');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('separator')).toHaveCount(1);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await a.getByRole('button', { name: 'Свернуть SFTP' }).click();
  await page.keyboard.type('ok');
  await expect.poll(() => streams.map(s => s.input)).toEqual(['ok', '']);
  expect(streams.map(s => s.files)).toEqual([[{ action: 'list', id: 1 }], []]);
});

test('завершение выбранного сеанса не прерывает ввод в поиске серверов', async ({ page }) => {
  const streams = await startApp(page);
  const a = await connect(page, 'search.test');
  const search = page.getByRole('textbox', { name: 'Поиск по серверам' });
  await search.fill('sta');
  streams[0].socket.send(Buffer.from(JSON.stringify({ type: 'ended', code: 0 })));
  await expect(a.getByRole('button', { name: /Подключиться снова/ })).toBeVisible();
  await expect(search).toBeFocused();
  await page.keyboard.type('ge');
  await expect(search).toHaveValue('stage');
});

test('четыре панели: лимит, выбор формы, разворачивание и закрытие без потери черновика', async ({ page }) => {
  await startApp(page);
  const right = page.getByRole('button', { name: 'Разделить вправо' });
  const down = page.getByRole('button', { name: 'Разделить вниз' });
  const panels = page.getByRole('region', { name: 'Новое подключение' });
  const host = panels.first().getByRole('textbox', { name: 'Сервер', exact: true });
  await host.fill('draft.test');
  await right.click();
  await down.click();
  const user = panels.first().getByRole('textbox', { name: 'Пользователь' });
  await user.click();
  await expect(user).toBeFocused();
  await page.keyboard.type('tester');
  await down.click();
  await expect(panels).toHaveCount(4);
  await expect(right).toBeDisabled();
  await expect(down).toBeDisabled();
  await expect(page.getByRole('separator')).toHaveCount(3);
  await expect.poll(async () => (await panels.nth(3).boundingBox())!.x).toEqual((await panels.first().boundingBox())!.x);
  await panels.first().getByRole('button', { name: 'Развернуть панель' }).click();
  await expect(panels).toHaveCount(1);
  await page.getByRole('button', { name: 'Восстановить раскладку' }).click();
  await expect(panels).toHaveCount(4);
  await panels.last().getByRole('button', { name: 'Закрыть панель' }).click();
  await expect(panels).toHaveCount(3);
  await expect(right).toBeEnabled();
  await expect(host).toHaveValue('draft.test');
  await expect(user).toHaveValue('tester');
});

test('маленькое окно: новая панель видна, прокручивается рабочая область, а не окно', async ({ page }) => {
  await page.setViewportSize({ width: 640, height: 480 });
  await startApp(page);
  for (let i = 0; i < 3; ++i) await page.getByRole('button', { name: 'Разделить вправо' }).click();
  const panels = page.getByRole('region', { name: 'Новое подключение' });
  await expect(panels.last()).toBeInViewport({ ratio: 0.95 });
  await expect(panels.last().getByRole('textbox', { name: 'Сервер', exact: true })).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(640);
  expect(await panels.evaluateAll(items => items.every(p => p.clientWidth >= 300 &&
    [...p.querySelectorAll('.center, .toolbar, footer')].every(el => el.scrollWidth <= el.clientWidth)))).toBe(true);
  await panels.last().getByRole('button', { name: 'Развернуть панель' }).click();
  await expect(panels).toHaveCount(1);
  await expect(panels.first()).toBeInViewport({ ratio: 0.95 });
});
