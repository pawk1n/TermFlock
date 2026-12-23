import { expect, test, type Locator, type Page } from '@playwright/test';

type Rect = { x: number; y: number; width: number; height: number };
type Point = { x: number; y: number };
type KeyLog = Window & { __keys?: string[] };

const slots = (page: Page) => page.locator('.pane-slot:not([hidden])');
const vertical = (page: Page) => page.locator('[role="separator"][aria-orientation="vertical"]');
const horizontal = (page: Page) => page.locator('[role="separator"][aria-orientation="horizontal"]');
const near = (actual: number, expected: number) => expect(actual).toBeCloseTo(expected, 3);
// Позицию после жеста или клавиши ждём, а не читаем сразу.
const settles = (read: () => Promise<number>, expected: number) => expect.poll(read).toBeCloseTo(expected, 3);

// Настоящая раскладка без SSH: подменяем только runtime Wails пустой базой профилей.
async function open(page: Page) {
  await page.route('**/wails/runtime.js', route => route.fulfill({
    contentType: 'text/javascript',
    body: 'export const Call={ByName:async()=>({profiles:[],folders:[]})};'
  }));
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Разделить вправо', exact: true })).toBeEnabled();
  await expect(slots(page)).toHaveCount(1);
}

async function box(target: Locator): Promise<Rect> {
  const rect = await target.boundingBox();
  if (!rect) throw new Error('Элемент не отображается');
  return rect;
}

async function split(page: Page, name: 'Разделить вправо' | 'Разделить вниз') {
  await page.getByRole('button', { name, exact: true }).click();
}

async function columns(page: Page): Promise<[Rect, Rect]> {
  return Promise.all([box(slots(page).nth(0)), box(slots(page).nth(1))]);
}

// Нажать главную кнопку в from и отпустить в to.
async function drag(page: Page, from: Point, to: Point) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 5 });
  await page.mouse.up();
}

const recordKeys = (page: Page) => page.evaluate(() => {
  const log = window as KeyLog;
  log.__keys = [];
  const keys = log.__keys;
  // Клавиши-модификаторы сами по себе не обрабатываются и проходят дальше.
  window.addEventListener('keydown', e => {
    if (!['Shift', 'Control', 'Alt', 'Meta'].includes(e.key)) keys.push(e.key);
  });
});
const recordedKeys = (page: Page) => page.evaluate(() => (window as KeyLog).__keys);

// Линия толщиной 1 px вплотную примыкает к обеим панелям и совпадает с ними по длине.
function betweenColumns(line: Rect, left: Rect, right: Rect) {
  expect(line.width).toBe(1);
  near(line.x, left.x + left.width);
  near(right.x, line.x + 1);
  near(line.y, left.y);
  near(line.height, left.height);
}

function betweenRows(line: Rect, top: Rect, bottom: Rect) {
  expect(line.height).toBe(1);
  near(line.y, top.y + top.height);
  near(bottom.y, line.y + 1);
  near(line.x, top.x);
  near(line.width, top.width);
}

test('кнопки делят выбранную панель; разделитель толщиной 1 px встаёт точно между контейнерами', async ({ page }) => {
  await open(page);
  const single = await box(slots(page));
  await split(page, 'Разделить вправо');
  await expect(vertical(page)).toHaveCount(1);
  await expect(slots(page)).toHaveCount(2);
  // Контейнеры в порядке создания: исходная панель слева, новая справа; поровну.
  const [left, right] = await columns(page);
  expect([left.x, left.y, left.height]).toEqual([single.x, single.y, single.height]);
  expect(left.width).toBe(Math.round((single.width - 1) / 2));
  expect(right.width).toBe(single.width - 1 - left.width);
  betweenColumns(await box(vertical(page)), left, right);
  // Вторая кнопка делит выбранную панель — новую, правую.
  await split(page, 'Разделить вниз');
  await expect(slots(page)).toHaveCount(3);
  await expect(vertical(page)).toHaveCount(1);
  await expect(horizontal(page)).toHaveCount(1);
  const [a, b, c] = await Promise.all([0, 1, 2].map(i => box(slots(page).nth(i))));
  // Новые контейнеры приходят в порядке создания: верхняя панель раньше нижней.
  expect([a.x, a.y, a.width, a.height]).toEqual([left.x, left.y, left.width, left.height]);
  expect([b.x, b.y, b.width, c.x, c.width]).toEqual([right.x, right.y, right.width, right.x, right.width]);
  expect(b.height).toBe(Math.round((right.height - 1) / 2));
  expect(c.height).toBe(right.height - 1 - b.height);
  betweenColumns(await box(vertical(page)), a, b);
  betweenRows(await box(horizontal(page)), b, c);
});

test('перетаскивание главной кнопкой сохраняет смещение хвата и упирается в минимумы панелей', async ({ page }) => {
  await open(page);
  await split(page, 'Разделить вправо');
  const sep = vertical(page);
  const x = async () => (await box(sep)).x;
  const [left, right] = await columns(page);
  const span = left.width + right.width; // ширина области без линии
  const start = await box(sep);
  const y = start.y + start.height - 40; // у нижнего конца линии, не по её центру
  // Захват на 3 px левее линии: во время жеста и после него указатель остаётся на 3 px левее неё.
  await page.mouse.move(start.x - 3, y);
  await page.mouse.down();
  const target = left.x + 360; // 60 px правее минимума левой панели
  await page.mouse.move(target, y, { steps: 5 });
  await settles(x, target + 3);
  await page.mouse.up();
  betweenColumns(await box(sep), ...(await columns(page)));
  // За пределами допустимого линия останавливается на минимуме панели.
  await drag(page, { x: target + 3, y }, { x: left.x + span - 100, y });
  await settles(x, left.x + span - 300);
  betweenColumns(await box(sep), ...(await columns(page)));
  await drag(page, { x: left.x + span - 300, y }, { x: left.x + 100, y });
  await settles(x, left.x + 300);
  betweenColumns(await box(sep), ...(await columns(page)));
  expect((await box(slots(page).nth(0))).width).toBe(300);
  // Побочная кнопка и захват вне области 9 px не начинают перетаскивание.
  await page.mouse.move(left.x + 302, y);
  await page.mouse.down({ button: 'middle' });
  await page.mouse.move(left.x + 382, y);
  await page.mouse.up({ button: 'middle' });
  await drag(page, { x: left.x + 295, y }, { x: left.x + 355, y });
  await settles(x, left.x + 300);
});

test('двойной щелчок возвращает границу на середину', async ({ page }) => {
  await open(page);
  await split(page, 'Разделить вправо');
  const sep = vertical(page);
  const x = async () => (await box(sep)).x;
  const [left, right] = await columns(page);
  const span = left.width + right.width;
  const start = await box(sep);
  const y = start.y + start.height / 2;
  await drag(page, { x: start.x, y }, { x: start.x - 130, y });
  await settles(x, start.x - 130);
  // Доля доступного хода округляется до целого процента.
  await expect(sep).toHaveAttribute('aria-valuenow', String(Math.round((left.width - 130) / span * 100)));
  await page.mouse.dblclick(start.x - 130, y);
  await settles(x, left.x + Math.round(span / 2));
  await expect(sep).toHaveAttribute('aria-valuenow', '50');
  betweenColumns(await box(sep), ...(await columns(page)));
});

test('вложенная горизонтальная граница смещена и следует за внешней', async ({ page }) => {
  await open(page);
  await split(page, 'Разделить вправо');
  await split(page, 'Разделить вниз');
  const column = vertical(page);
  const row = horizontal(page);
  const cx = async () => (await box(column)).x;
  const ry = async () => (await box(row)).y;
  const [a, b, c] = await Promise.all([0, 1, 2].map(i => box(slots(page).nth(i))));
  const outer = await box(column);
  const inner = await box(row);
  // Горизонтальная линия лежит только в правой колонке и начинается за вертикальной.
  near(inner.x, outer.x + 1);
  near(inner.width, b.width);
  betweenColumns(outer, a, b);
  betweenRows(inner, b, c);
  // Внешняя граница ушла влево: внутренняя сместилась вместе с колонкой, не меняя своей доли.
  const y = outer.y + 20;
  await drag(page, { x: outer.x, y }, { x: outer.x - 150, y });
  await settles(cx, outer.x - 150);
  const [a2, b2, c2] = await Promise.all([0, 1, 2].map(i => box(slots(page).nth(i))));
  const outer2 = await box(column);
  const inner2 = await box(row);
  near(inner2.x, outer2.x + 1);
  near(inner2.y, inner.y);
  near(inner2.width, b2.width);
  betweenColumns(outer2, a2, b2);
  betweenRows(inner2, b2, c2);
  // Внутреннюю границу тянут за её правый конец: меняется только правая колонка.
  const end = inner2.x + inner2.width - 24;
  await drag(page, { x: end, y: inner2.y }, { x: end, y: inner2.y + 70 });
  await settles(ry, inner2.y + 70);
  const [a3, b3, c3] = await Promise.all([0, 1, 2].map(i => box(slots(page).nth(i))));
  expect([a3.x, a3.y, a3.width, a3.height]).toEqual([a2.x, a2.y, a2.width, a2.height]);
  expect([b3.x, b3.y, b3.width, c3.width]).toEqual([b2.x, b2.y, b2.width, c2.width]);
  expect(b3.height + c3.height).toBe(b2.height + c2.height);
  betweenColumns(await box(column), a3, b3);
  betweenRows(await box(row), b3, c3);
  // На той же высоте в левой колонке области захвата нет.
  await drag(page, { x: a3.x + 12, y: inner2.y + 70 }, { x: a3.x + 12, y: inner2.y + 130 });
  await settles(ry, inner2.y + 70);
});

test('жест прерывается при изменении размеров окна, blur и pointercancel', async ({ page }) => {
  await open(page);
  await split(page, 'Разделить вправо');
  const sep = vertical(page);
  const x = async () => (await box(sep)).x;
  const [left, right] = await columns(page);
  const start = await box(sep);
  const y = start.y + start.height / 2;
  await page.mouse.move(start.x, y);
  await page.mouse.down();
  await page.mouse.move(start.x - 120, y, { steps: 4 });
  await settles(x, start.x - 120);
  const held = await box(sep);
  // Кнопка всё ещё нажата, но область изменилась: доля сохраняется, жест завершён.
  const share = (held.x - left.x) / (left.width + right.width);
  const width = async () => (await columns(page)).reduce((sum, r) => sum + r.width, 0);
  await page.setViewportSize({ width: 1000, height: 600 });
  await expect.poll(width).not.toBe(left.width + right.width);
  await page.mouse.move(held.x + 200, y);
  const [left2, right2] = await columns(page);
  await settles(x, left2.x + Math.max(300, Math.round((left2.width + right2.width) * share)));
  await page.mouse.up();
  // Окно вернулось к прежним размерам; двойной щелчок ставит границу на середину.
  await page.setViewportSize({ width: 1280, height: 720 });
  await expect.poll(width).toBe(left.width + right.width);
  await page.mouse.dblclick((await box(sep)).x, y);
  await settles(x, start.x);
  // Новый жест работает как обычно.
  await drag(page, { x: start.x, y }, { x: start.x + 40, y });
  await settles(x, start.x + 40);
  // Окно потеряло фокус во время жеста.
  await page.mouse.move(start.x + 40, y);
  await page.mouse.down();
  await page.mouse.move(start.x - 60, y);
  await settles(x, start.x - 60);
  await page.evaluate(() => window.dispatchEvent(new Event('blur')));
  await page.mouse.move(start.x - 360, y);
  await settles(x, start.x - 60);
  await page.mouse.up();
  // Браузер отменил указатель.
  await page.mouse.move(start.x - 60, y);
  await page.mouse.down();
  await page.mouse.move(start.x + 40, y);
  await settles(x, start.x + 40);
  await sep.dispatchEvent('pointercancel', { pointerType: 'mouse' });
  await page.mouse.move(start.x + 340, y);
  await settles(x, start.x + 40);
  await page.mouse.up();
});

test('закрытие вложенной панели прерывает жест даже при неизменной геометрии внешней границы', async ({ page }) => {
  await open(page);
  await split(page, 'Разделить вправо');
  await split(page, 'Разделить вниз');
  const sep = vertical(page);
  const { x, y } = await box(sep);
  await page.mouse.move(x, y + 20);
  await page.mouse.down();
  await page.mouse.move(x + 30, y + 20);
  await settles(async () => (await box(sep)).x, x + 30);
  await page.keyboard.press('Control+Shift+w');
  await expect(slots(page)).toHaveCount(2);
  await page.mouse.move(x + 120, y + 20);
  await page.mouse.up();
  near((await box(sep)).x, x + 30);
  await expect(slots(page).last().getByRole('textbox', { name: 'Сервер', exact: true })).toBeFocused();
  await drag(page, { x: x + 30, y: y + 20 }, { x, y: y + 20 });
  await settles(async () => (await box(sep)).x, x);
  expect(await page.pageErrors()).toEqual([]);
});

test('стрелки двигают границу, Enter выравнивает; обработанные клавиши не уходят дальше разделителя', async ({ page }) => {
  await open(page);
  await split(page, 'Разделить вправо');
  await split(page, 'Разделить вниз');
  const column = vertical(page);
  const row = horizontal(page);
  const cx = async () => (await box(column)).x;
  const ry = async () => (await box(row)).y;
  const [left, right] = await Promise.all([0, 1].map(i => box(slots(page).nth(i))));
  await recordKeys(page);
  await column.focus();
  await expect(column).toBeFocused();
  const x = (await box(column)).x;
  await page.keyboard.press('ArrowRight');
  await settles(cx, x + 10);
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('ArrowLeft');
  await settles(cx, x - 10);
  await page.keyboard.press('Shift+ArrowRight');
  await settles(cx, x + 40);
  // У минимума панели граница останавливается.
  for (let i = 0; i < 40; i++) await page.keyboard.press('ArrowLeft');
  await settles(cx, left.x + 300);
  await page.keyboard.press('Enter');
  await settles(cx, left.x + Math.round((left.width + right.width) / 2));
  await expect(column).toHaveAttribute('aria-valuenow', '50');
  await expect(column).toBeFocused();
  // Стрелка поперёк оси не двигает границу и проходит дальше — как не обработанная.
  await row.focus();
  const y = (await box(row)).y;
  await page.keyboard.press('ArrowDown');
  await settles(ry, y + 10);
  await page.keyboard.press('ArrowRight');
  await settles(ry, y + 10);
  expect(await recordedKeys(page)).toEqual(['ArrowRight']);
  await expect(row).toBeFocused();
});
