// Автотесты логики файловой панели SFTP: фильтр каталога со скрытыми файлами
// и постраничным выводом, полные пути и закладки папок (устаревшие ответы RPC,
// смена профиля, скрытие и обрыв). Только sftpBrowser.ts — без DOM и Svelte.
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  createBookmarks, failureText, filterEntries, hasBookmark, isAbsolute, joinPath, listingView, matches,
  pageSize, sortBookmarks, toBookmarks
} from './sftpBrowser.ts';
import type { Bookmark, BookmarkAction, BookmarkView } from './sftpBrowser.ts';
import type { RemoteEntry } from './stream.ts';

const entry = (name: string, kind: RemoteEntry['kind'] = 'file'): RemoteEntry =>
  ({ name, kind, size: 0, mtime: 0, mode: '', owner: '0:0' });
const mark = (id: number, path: string, profileId = 7): Bookmark => ({ id, profileId, path });
const names = (items: RemoteEntry[]) => items.map(item => item.name);
const paths = (items: Bookmark[]) => items.map(item => item.path);
const listed = (items: Bookmark[]) => ({ items });

describe('фильтр каталога', () => {
  const listing = [
    entry('src', 'dir'), entry('Docs', 'dir'), entry('README.md'), entry('readme.txt'), entry('Makefile'),
    entry('.bashrc'), entry('.Config', 'dir'), entry('my documents')
  ];

  it('подстрока имени без учёта регистра, порядок каталога сохраняется', () => {
    assert.deepEqual(names(filterEntries(listing, 'read', true)), ['README.md', 'readme.txt']);
    assert.deepEqual(names(filterEntries(listing, 'oc', true)), ['Docs', 'my documents']);
    assert.deepEqual(names(filterEntries(listing, 'MY DOC', true)), ['my documents']);
    assert.deepEqual(names(filterEntries(listing, 'makefile', true)), ['Makefile']);
    assert.deepEqual(names(filterEntries(listing, 'src/', true)), [], 'ищется имя, а не путь');
  });

  it('пустой запрос и одни пробелы показывают всё', () => {
    assert.deepEqual(filterEntries(listing, '', true), listing);
    assert.deepEqual(filterEntries(listing, '   ', true), listing);
    assert.equal(matches('', ''), true);
    assert.equal(matches('.bashrc', ''), true);
    assert.equal(matches('', 'a'), false);
  });

  it('пробелы по краям запроса отбрасываются, внутренние — часть имени', () => {
    assert.deepEqual(names(filterEntries(listing, '  my doc ', true)), ['my documents']);
    assert.deepEqual(names(filterEntries(listing, 'my documents', true)), ['my documents']);
    assert.deepEqual(names(filterEntries(listing, 'my  documents', true)), []);
  });

  it('выключенный глаз скрывает точечные имена, даже если они подходят под запрос', () => {
    assert.deepEqual(names(filterEntries(listing, '', false)), ['src', 'Docs', 'README.md', 'readme.txt', 'Makefile', 'my documents']);
    assert.deepEqual(names(filterEntries(listing, 'config', false)), []);
    assert.deepEqual(names(filterEntries(listing, 'config', true)), ['.Config']);
    assert.deepEqual(names(filterEntries(listing, 'c', false)), ['src', 'Docs', 'my documents']);
    assert.deepEqual(names(filterEntries(listing, 'c', true)), ['src', 'Docs', '.bashrc', '.Config', 'my documents']);
    assert.deepEqual(names(filterEntries(listing, 'zzz', true)), []);
  });

  it('кириллица и спецсимволы ищутся как есть', () => {
    const cyrillic = [entry('Отчёт.docx'), entry('отчёт май.docx'), entry('Прочее'), entry('файл (1).txt')];
    assert.deepEqual(names(filterEntries(cyrillic, 'ОТЧ', true)), ['Отчёт.docx', 'отчёт май.docx']);
    assert.deepEqual(names(filterEntries(cyrillic, 'Ё', true)), ['Отчёт.docx', 'отчёт май.docx']);
    assert.deepEqual(names(filterEntries(cyrillic, '(1)', true)), ['файл (1).txt']);
    assert.deepEqual(filterEntries([], 'чт', true), []);
  });
});

describe('постраничный вывод и выделение', () => {
  const many = Array.from({ length: 451 }, (_, i) => entry(`file-${String(i).padStart(3, '0')}`));
  const page = (n: number) => listingView(many, undefined, '', true, n);

  it('страница — 200 строк отфильтрованного списка', () => {
    assert.equal(pageSize, 200);
    assert.equal(page(0).shown.length, 200);
    assert.equal(page(2).shown.length, 51);
    assert.equal(page(0).total, 451);
    assert.equal(page(0).shown[0].name, 'file-000');
    assert.equal(page(2).shown[0].name, 'file-400');
    assert.equal(page(0).empty, '');
  });

  it('фильтр сужает основание страниц: 230 совпадений — это 200 и 30', () => {
    const catalog = [
      ...Array.from({ length: 230 }, (_, i) => entry(`log-${i}`)),
      ...Array.from({ length: 20 }, (_, i) => entry(`tmp-${i}`))
    ];
    const first = listingView(catalog, undefined, 'LOG-', true, 0);
    const second = listingView(catalog, undefined, 'LOG-', true, 1);
    const all = listingView(catalog, undefined, '', true, 1);
    assert.equal(first.total, 230);
    assert.equal(first.shown.length, 200);
    assert.equal(second.shown.length, 30);
    assert.equal(second.shown[0].name, 'log-200');
    assert.equal(all.total, 250);
    assert.equal(all.shown.length, 50);
    assert.equal(all.shown[0].name, 'log-200', 'фильтр не меняет порядок страниц без него');
    assert.equal(all.shown[30].name, 'tmp-0');
  });

  it('страница за пределами списка не выдаёт себя за пустую папку', () => {
    const beyond = page(3);
    assert.equal(beyond.shown.length, 0);
    assert.equal(beyond.total, 451);
    assert.equal(beyond.empty, '');
  });

  it('выделение остаётся, только пока та же запись видна на текущей странице', () => {
    const first = many[0], last = many[450];
    assert.equal(listingView(many, first, '', true, 0).selected, first);
    assert.equal(listingView(many, last, '', true, 2).selected, last);
    assert.equal(listingView(many, last, '', true, 0).selected, undefined, 'другая страница');
    assert.equal(listingView(many, first, 'file-400', true, 0).selected, undefined, 'скрыт фильтром');
    assert.equal(listingView(many, undefined, '', true, 0).selected, undefined);
    const hidden = [entry('.secret'), entry('a')];
    assert.equal(listingView(hidden, hidden[0], '', false, 0).selected, undefined, 'скрыт глазом');
    assert.equal(listingView(hidden, hidden[0], '', true, 0).selected, hidden[0]);
    assert.equal(listingView(many, entry('file-000'), '', true, 0).selected, undefined, 'ту же имя, другой объект');
  });

  it('пустой список объясняет причину', () => {
    const hidden = [entry('.a'), entry('.config', 'dir')];
    const mixed = [...hidden, entry('notes.txt'), entry('config.yml')];
    assert.equal(listingView([], undefined, '', false, 0).empty, 'Папка пуста');
    assert.equal(listingView(hidden, undefined, '', false, 0).empty, 'В папке только скрытые файлы');
    assert.equal(listingView(hidden, undefined, '', true, 0).empty, '');
    assert.equal(listingView(mixed, undefined, 'notes', false, 0).empty, '');
    assert.equal(listingView(mixed, undefined, 'zzz', false, 0).empty, 'Ничего не найдено');
    assert.equal(listingView(mixed, undefined, 'zzz', true, 0).empty, 'Ничего не найдено');
    assert.equal(listingView(mixed, undefined, '.a', false, 0).empty, 'Подходят только скрытые файлы');
    assert.equal(listingView(mixed, undefined, '.a', true, 0).empty, '');
    assert.equal(listingView(mixed, undefined, 'config', true, 0).empty, '');
  });
});

describe('полный путь объекта', () => {
  it('каталог и имя соединяются через «/», корень — без двойной косой', () => {
    assert.equal(joinPath('/', 'etc'), '/etc');
    assert.equal(joinPath('/home/user', 'a.txt'), '/home/user/a.txt');
    assert.equal(joinPath('/home/user/', 'a.txt'), '/home/user/a.txt');
    assert.equal(joinPath('', 'a.txt'), '/a.txt');
    assert.equal(joinPath('/home/моя папка', 'файл (1).txt'), '/home/моя папка/файл (1).txt');
    assert.equal(joinPath('/', '.bashrc'), '/.bashrc');
  });

  it('закладке годится только абсолютный путь', () => {
    assert.equal(isAbsolute('/'), true);
    assert.equal(isAbsolute('/var/www'), true);
    assert.equal(isAbsolute(''), false);
    assert.equal(isAbsolute('var/www'), false);
    assert.equal(isAbsolute('./var'), false);
    assert.equal(isAbsolute('C:\\var'), false);
  });
});

describe('закладки: ответ RPC', () => {
  it('список сортируется по пути без учёта регистра, повторы пути и id отбрасываются', () => {
    const raw = { items: [mark(2, '/var'), mark(1, '/Etc/nginx'), mark(3, '/app'), mark(3, '/dup-id'), mark(9, '/app')] };
    assert.deepEqual(toBookmarks(raw), [mark(3, '/app'), mark(1, '/Etc/nginx'), mark(2, '/var')]);
    assert.deepEqual(toBookmarks({ items: [] }), []);
    assert.deepEqual(toBookmarks({}), []);
    assert.deepEqual(toBookmarks(undefined), []);
    assert.deepEqual(toBookmarks({ items: 'не массив' }), []);
  });

  it('повреждённые записи не попадают в список', () => {
    const raw = { items: [
      null, 5, 'x', {}, { id: '1', path: '/a' }, { id: 0, path: '/b' }, { id: -1, path: '/c' }, { id: 1.5, path: '/d' },
      { id: 4 }, { id: 5, path: '' }, { id: 6, path: 7 }, { id: Number.MAX_SAFE_INTEGER + 1, path: '/h' }, mark(8, '/ok')
    ] };
    assert.deepEqual(toBookmarks(raw), [mark(8, '/ok')]);
  });

  it('без profileId запись получает нулевой профиль', () => {
    assert.deepEqual(toBookmarks({ items: [{ id: 3, path: '/a' }] }), [{ id: 3, profileId: 0, path: '/a' }]);
  });

  it('сортировка не меняет исходный массив; hasBookmark сравнивает путь точно', () => {
    const items = [mark(2, '/b'), mark(1, '/A')];
    assert.deepEqual(paths(sortBookmarks(items)), ['/A', '/b']);
    assert.deepEqual(paths(items), ['/b', '/A']);
    assert.equal(hasBookmark(items, '/b'), true);
    assert.equal(hasBookmark(items, '/B'), false);
    assert.equal(hasBookmark([], '/'), false);
  });

  it('текст отказа: сообщение ошибки как есть, недоступный runtime — общая фраза', () => {
    assert.equal(failureText(new Error('база заблокирована')), 'база заблокирована');
    assert.equal(failureText(new Error('  ')), 'База подключений недоступна.');
    assert.equal(failureText(new TypeError("Cannot read properties of undefined (reading 'ByName')")), 'База подключений недоступна.');
    assert.equal(failureText('строка'), 'База подключений недоступна.');
    assert.equal(failureText(undefined, 'Другой текст'), 'Другой текст');
  });
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

// Панель с фиктивным RPC: каждый запрос попадает в sent, ответ выдаёт тест,
// когда ему нужно. seen — все состояния, которые получили подписчики.
function harness() {
  const sent: BookmarkAction[] = [];
  const inbox: Array<ReturnType<typeof deferred<unknown>>> = [];
  const notes: Array<[text: string, failed: boolean]> = [];
  const seen: BookmarkView[] = [];
  const bookmarks = createBookmarks({
    request(action) {
      sent.push(action);
      const reply = deferred<unknown>();
      inbox.push(reply);
      return reply.promise;
    },
    notify: (text, failed) => notes.push([text, failed])
  });
  bookmarks.subscribe(view => seen.push(view));
  return { bookmarks, sent, inbox, notes, seen };
}

// Ответ получен, но продолжение промиса выполнится позже: даём ему ход.
const settle = () => new Promise<void>(done => setImmediate(done));

describe('закладки: состояние панели', () => {
  it('отбрасывает чужие пути и запоздалый ответ после возврата к прежнему ID', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/a' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/other', 6), mark(2, 'relative'), mark(3, '/b')]));
    await settle();
    assert.deepEqual(paths(h.bookmarks.view.items), ['/b']);
    assert.equal(h.bookmarks.add(), true);
    h.bookmarks.context({ profileId: 0 });
    h.bookmarks.context({ profileId: 7 });
    h.inbox[2].resolve(listed([mark(4, '/new')]));
    await settle();
    h.inbox[1].resolve(listed([mark(5, '/old')]));
    await settle();
    assert.deepEqual(paths(h.bookmarks.view.items), ['/new']);
  });
  it('каждое открытие читает список текущего профиля; закрытие очищает его', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/var/www' });
    h.bookmarks.show();
    assert.deepEqual(h.sent, [{ action: 'list', profileId: 7 }]);
    assert.equal(h.bookmarks.view.phase, 'loading');
    h.inbox[0].resolve(listed([mark(2, '/etc'), mark(1, '/var/www')]));
    await settle();
    assert.equal(h.bookmarks.view.phase, 'ready');
    assert.deepEqual(paths(h.bookmarks.view.items), ['/etc', '/var/www']);
    assert.equal(h.bookmarks.view.current, true);
    h.bookmarks.hide();
    h.bookmarks.hide();
    assert.equal(h.bookmarks.view.phase, 'closed');
    assert.deepEqual(h.bookmarks.view.items, []);
    assert.equal(h.bookmarks.view.current, false);
    h.bookmarks.show();
    assert.equal(h.sent.length, 2);
    h.inbox[1].resolve(listed([mark(1, '/var/www')]));
    await settle();
    assert.deepEqual(paths(h.bookmarks.view.items), ['/var/www']);
    assert.deepEqual(h.notes, [], 'открытый список не дублирует сообщения в панель');
  });

  it('без сохранённого профиля запросов нет, изменения недоступны', () => {
    const h = harness();
    h.bookmarks.context({ profileId: 0, path: '/var/www' });
    h.bookmarks.show();
    assert.equal(h.bookmarks.view.phase, 'ready');
    assert.deepEqual(h.sent, []);
    assert.equal(h.bookmarks.add(), false);
    h.bookmarks.askRemove(1);
    assert.equal(h.bookmarks.remove(1), false);
    assert.equal(h.sent.length, 0);
  });

  it('ответ списка, пришедший после закрытия, не показывается и ничего не открывает', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/var/www' });
    h.bookmarks.show();
    h.bookmarks.hide();
    const before = h.seen.length;
    h.inbox[0].resolve(listed([mark(1, '/etc')]));
    await settle();
    assert.equal(h.seen.length, before, 'состояние не изменилось');
    assert.equal(h.bookmarks.view.phase, 'closed');
    assert.equal(h.bookmarks.go(1), undefined);
  });

  it('из двух открытых списков показывается только последний', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/' });
    h.bookmarks.show();
    h.bookmarks.hide();
    h.bookmarks.show();
    assert.equal(h.sent.length, 2);
    h.inbox[1].resolve(listed([mark(2, '/new')]));
    await settle();
    assert.deepEqual(paths(h.bookmarks.view.items), ['/new']);
    h.inbox[0].resolve(listed([mark(1, '/old')]));
    await settle();
    assert.deepEqual(paths(h.bookmarks.view.items), ['/new']);
  });

  it('смена профиля отбрасывает чужой ответ и читает новый профиль без перехода', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 5, path: '/a' });
    h.bookmarks.show();
    h.bookmarks.context({ profileId: 6 });
    assert.deepEqual(h.sent, [{ action: 'list', profileId: 5 }, { action: 'list', profileId: 6 }]);
    h.inbox[0].resolve(listed([mark(9, '/secret-of-five', 5)]));
    await settle();
    assert.equal(h.bookmarks.view.phase, 'loading');
    assert.deepEqual(h.bookmarks.view.items, []);
    h.inbox[1].resolve(listed([mark(2, '/six', 6)]));
    await settle();
    assert.deepEqual(h.bookmarks.view.items, [mark(2, '/six', 6)]);
    // Готовый список тоже не переживает смену профиля.
    h.bookmarks.context({ profileId: 8 });
    assert.equal(h.bookmarks.view.phase, 'loading');
    assert.deepEqual(h.bookmarks.view.items, []);
    h.inbox[2].resolve(listed([mark(3, '/eight', 8)]));
    await settle();
    assert.deepEqual(h.bookmarks.view.items, [mark(3, '/eight', 8)]);
    // При закрытом списке смена профиля ничего не читает.
    h.bookmarks.hide();
    h.bookmarks.context({ profileId: 9 });
    assert.equal(h.sent.length, 3);
    assert.equal(h.bookmarks.view.phase, 'closed');
  });

  it('смена папки и занятости SFTP не трогает открытый список', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/a' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/a')]));
    await settle();
    assert.equal(h.bookmarks.view.current, true);
    h.bookmarks.context({ path: '/b', busy: true });
    assert.equal(h.bookmarks.view.phase, 'ready');
    assert.deepEqual(paths(h.bookmarks.view.items), ['/a']);
    assert.equal(h.bookmarks.view.current, false);
    assert.equal(h.sent.length, 1);
  });

  it('сбой загрузки показывает причину и читается заново по «Повторить»', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/' });
    h.bookmarks.show();
    h.inbox[0].reject(new Error('файл базы занят'));
    await settle();
    assert.equal(h.bookmarks.view.phase, 'failed');
    assert.equal(h.bookmarks.view.error, 'файл базы занят');
    assert.equal(h.bookmarks.go(1), undefined);
    assert.equal(h.bookmarks.retry(), undefined);
    assert.equal(h.sent.length, 2);
    h.inbox[1].resolve(listed([]));
    await settle();
    assert.equal(h.bookmarks.view.phase, 'ready');
    assert.equal(h.bookmarks.view.error, '');
    h.bookmarks.retry();
    assert.equal(h.sent.length, 2, 'повтор возможен только после сбоя');
    assert.deepEqual(h.notes, [], 'ошибка остаётся в списке');
  });

  it('добавление: один save с текущим путём, ответ обновляет список, повтор отклонён', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/var/www' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/etc')]));
    await settle();
    assert.equal(h.bookmarks.add(), true);
    assert.deepEqual(h.sent[1], { action: 'save', profileId: 7, path: '/var/www' });
    assert.equal(h.bookmarks.view.working, 'save');
    assert.equal(h.bookmarks.add(), false, 'пока идёт запись, вторая не отправляется');
    h.bookmarks.askRemove(1);
    assert.equal(h.bookmarks.view.removing, null);
    assert.equal(h.bookmarks.remove(1), false);
    h.inbox[1].resolve({ items: [mark(1, '/etc'), mark(5, '/var/www')], savedId: 5 });
    await settle();
    assert.equal(h.bookmarks.view.working, '');
    assert.equal(h.bookmarks.view.message, 'Закладка добавлена: /var/www');
    assert.equal(h.bookmarks.view.error, '');
    assert.equal(h.bookmarks.view.current, true);
    assert.deepEqual(paths(h.bookmarks.view.items), ['/etc', '/var/www']);
    assert.equal(h.bookmarks.add(), false, 'папка уже в закладках');
    assert.equal(h.sent.length, 2);
  });

  it('добавлять можно только абсолютный путь сохранённого профиля', () => {
    const h = harness();
    h.bookmarks.context({ profileId: 0, path: '/var/www' });
    h.bookmarks.show();
    assert.equal(h.bookmarks.add(), false);
    h.bookmarks.context({ profileId: 7, path: '' });
    assert.equal(h.bookmarks.add(), false, 'папка ещё не открыта');
    h.bookmarks.context({ path: 'relative' });
    assert.equal(h.bookmarks.add(), false);
    assert.deepEqual(h.sent.map(action => action.action), ['list'], 'смена профиля перечитывает открытый список');
  });

  it('ответ без items дополняет известный список по savedId', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/var/www' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/etc')]));
    await settle();
    h.bookmarks.add();
    h.inbox[1].resolve({ savedId: 9 });
    await settle();
    assert.deepEqual(h.bookmarks.view.items, [mark(1, '/etc'), mark(9, '/var/www')]);
    assert.equal(h.bookmarks.view.current, true);
    // Без savedId запись остаётся в списке, но удалить её нельзя.
    h.bookmarks.context({ path: '/new' });
    h.bookmarks.add();
    assert.deepEqual(h.sent[2], { action: 'save', profileId: 7, path: '/new' });
    h.inbox[2].resolve({});
    await settle();
    assert.deepEqual(h.bookmarks.view.items, [mark(1, '/etc'), mark(0, '/new'), mark(9, '/var/www')]);
    h.bookmarks.askRemove(0);
    assert.equal(h.bookmarks.view.removing, null);
    assert.equal(h.bookmarks.remove(0), false);
  });

  it('отказ добавления виден в списке и позволяет попробовать снова', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/a' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([]));
    await settle();
    h.bookmarks.add();
    h.inbox[1].reject(new Error('диск заполнен'));
    await settle();
    assert.equal(h.bookmarks.view.working, '');
    assert.equal(h.bookmarks.view.error, 'Не удалось добавить закладку: диск заполнен');
    assert.equal(h.bookmarks.view.message, '');
    assert.equal(h.bookmarks.add(), true);
    assert.equal(h.sent.length, 3);
    assert.deepEqual(h.notes, []);
  });

  it('ответ добавления после закрытия сообщает панели, после смены профиля игнорируется', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/a' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([]));
    await settle();
    h.bookmarks.add();
    h.bookmarks.hide();
    const before = h.seen.length;
    h.inbox[1].resolve({ items: [mark(1, '/a')], savedId: 1 });
    await settle();
    assert.deepEqual(h.notes, [['Закладка добавлена: /a', false]]);
    assert.equal(h.bookmarks.view.phase, 'closed', 'ответ не открывает список заново');
    assert.deepEqual(h.bookmarks.view.items, [], 'закрытый список остаётся пустым');
    assert.equal(h.bookmarks.view.working, '');
    assert.ok(h.seen.length > before, 'список узнаёт, что запись закончилась');
    // Другой профиль: ответ прежнего не показывается и не уведомляет.
    h.bookmarks.show();
    h.inbox[2].resolve(listed([]));
    await settle();
    h.bookmarks.add();
    h.bookmarks.context({ profileId: 8 });
    const seen = h.seen.length;
    h.inbox[3].resolve({ items: [mark(1, '/a')] });
    await settle();
    assert.equal(h.notes.length, 1);
    assert.equal(h.bookmarks.view.error, '');
    assert.equal(h.bookmarks.view.phase, 'loading');
    h.inbox[4].resolve(listed([]));
    await settle();
    assert.ok(h.seen.length >= seen);
    assert.deepEqual(h.bookmarks.view.items, [], 'закладка прежнего профиля не попала в список');
  });

  it('обрыв панели: поздние ответы не меняют состояние и не уведомляют', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/c' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/a'), mark(2, '/b')]));
    await settle();
    assert.equal(h.bookmarks.add(), true);
    h.bookmarks.askRemove(2);
    h.bookmarks.dispose();
    const before = h.seen.length;
    assert.equal(h.bookmarks.remove(2), false);
    assert.equal(h.bookmarks.add(), false);
    assert.equal(h.bookmarks.go(2), undefined);
    h.bookmarks.show();
    h.bookmarks.retry();
    h.bookmarks.context({ profileId: 8 });
    assert.equal(h.sent.length, 2);
    h.inbox[1].resolve({ items: [] });
    await settle();
    assert.equal(h.seen.length, before);
    assert.deepEqual(h.notes, []);
    assert.equal(h.bookmarks.view.working, 'save', 'состояние замерло');
    assert.equal(h.bookmarks.view.phase, 'ready');
  });

  it('удаление: вопрос, подтверждение и одна отправка delete по id закладки', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/c' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/a'), mark(2, '/b')]));
    await settle();
    assert.equal(h.bookmarks.remove(2), false, 'без вопроса ничего не отправляется');
    h.bookmarks.askRemove(2);
    assert.equal(h.bookmarks.view.removing, 2);
    h.bookmarks.askRemove(1);
    assert.equal(h.bookmarks.view.removing, 1, 'новый вопрос заменяет прежний');
    h.bookmarks.cancelRemove();
    assert.equal(h.bookmarks.view.removing, null);
    assert.equal(h.sent.length, 1);
    h.bookmarks.askRemove(2);
    assert.equal(h.bookmarks.remove(1), false, 'подтверждается только спрошенная закладка');
    assert.equal(h.bookmarks.remove(2), true);
    assert.deepEqual(h.sent[1], { action: 'delete', profileId: 7, id: 2 });
    assert.equal(h.bookmarks.view.working, 'delete');
    assert.equal(h.bookmarks.view.removing, null);
    assert.equal(h.bookmarks.remove(2), false, 'повторно не отправляется');
    h.bookmarks.askRemove(1);
    assert.equal(h.bookmarks.view.removing, null, 'пока идёт запись, вопрос не задаётся');
    h.inbox[1].resolve(listed([mark(1, '/a')]));
    await settle();
    assert.equal(h.bookmarks.view.message, 'Закладка удалена: /b');
    assert.equal(h.bookmarks.view.working, '');
    assert.deepEqual(paths(h.bookmarks.view.items), ['/a']);
    // Ответ без items убирает закладку из известного списка.
    h.bookmarks.askRemove(1);
    assert.equal(h.bookmarks.remove(1), true);
    h.inbox[2].resolve({});
    await settle();
    assert.deepEqual(paths(h.bookmarks.view.items), []);
    h.bookmarks.askRemove(99);
    assert.equal(h.bookmarks.view.removing, null, 'чужой id не задаёт вопрос');
    assert.equal(h.bookmarks.remove(99), false);
    assert.equal(h.sent.length, 3);
  });

  it('отказ удаления показывается в списке, а после закрытия — панели', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([mark(1, '/a'), mark(2, '/b')]));
    await settle();
    h.bookmarks.askRemove(1);
    h.bookmarks.remove(1);
    h.inbox[1].reject(new Error('нет доступа'));
    await settle();
    assert.equal(h.bookmarks.view.error, 'Не удалось удалить закладку: нет доступа');
    assert.equal(h.bookmarks.view.working, '');
    assert.deepEqual(paths(h.bookmarks.view.items), ['/a', '/b'], 'закладка остаётся');
    h.bookmarks.askRemove(2);
    h.bookmarks.remove(2);
    h.bookmarks.hide();
    h.inbox[2].resolve({ items: [mark(1, '/a')] });
    await settle();
    assert.deepEqual(h.notes, [['Закладка удалена: /b', false]]);
    assert.equal(h.bookmarks.view.phase, 'closed');
  });

  it('переход по закладке — только явно, по готовому списку и вне занятости SFTP', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/home', busy: false });
    assert.equal(h.bookmarks.go(1), undefined, 'закрытый список');
    h.bookmarks.show();
    assert.equal(h.bookmarks.go(1), undefined, 'список ещё читается');
    h.inbox[0].resolve(listed([mark(1, '/srv'), mark(2, '/srv/data')]));
    await settle();
    h.bookmarks.context({ busy: true });
    assert.equal(h.bookmarks.go(1), undefined, 'идёт операция SFTP');
    assert.equal(h.bookmarks.view.phase, 'ready', 'список остаётся открытым');
    h.bookmarks.context({ busy: false });
    assert.equal(h.bookmarks.go(99), undefined, 'чужой id');
    assert.equal(h.bookmarks.go(1), '/srv');
    assert.equal(h.bookmarks.view.phase, 'closed');
    assert.equal(h.bookmarks.go(2), undefined);
    assert.deepEqual(h.sent, [{ action: 'list', profileId: 7 }], 'переход не обращается к базе');
  });

  it('список, прочитанный раньше выполненного изменения, перечитывается', async () => {
    const h = harness();
    h.bookmarks.context({ profileId: 7, path: '/var/www' });
    h.bookmarks.show();
    h.inbox[0].resolve(listed([]));
    await settle();
    h.bookmarks.add();
    h.bookmarks.hide();
    h.bookmarks.show();
    assert.equal(h.sent.length, 3);
    assert.equal(h.bookmarks.view.phase, 'loading');
    h.inbox[1].resolve({ items: [mark(1, '/var/www')], savedId: 1 });
    await settle();
    assert.equal(h.bookmarks.view.phase, 'ready', 'добавление завершает чтение');
    assert.deepEqual(paths(h.bookmarks.view.items), ['/var/www']);
    h.inbox[2].resolve(listed([]));
    await settle();
    assert.equal(h.sent.length, 4, 'устаревший список перечитан');
    h.inbox[3].resolve(listed([mark(1, '/var/www')]));
    await settle();
    assert.equal(h.bookmarks.view.message, 'Закладка добавлена: /var/www', 'перечитывание не стирает итог');
    assert.deepEqual(paths(h.bookmarks.view.items), ['/var/www']);
  });

  it('unsubscribe прекращает уведомления', () => {
    const h = harness();
    let calls = 0;
    const stop = h.bookmarks.subscribe(() => { calls++; });
    h.bookmarks.context({ profileId: 7, path: '/a' });
    h.bookmarks.show();
    assert.equal(calls, 2);
    stop();
    stop();
    h.bookmarks.hide();
    assert.equal(calls, 2);
    assert.equal(h.seen.length, 3, 'исходная подписка работает');
  });
});
