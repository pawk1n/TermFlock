// Чистая логика файловой панели SFTP: фильтр каталога вместе со скрытыми файлами
// и постраничным выводом, полные пути объектов и состояние закладок папок.
// Без DOM, Svelte и потока Wails: модуль проверяется под Node
// (sftpBrowser.test.ts), SftpPanel.svelte и SftpBookmarks.svelte только
// показывают результат и передают сюда события интерфейса.
import type { RemoteEntry } from './stream.ts';

// Строк на страницу: панель читает каталог целиком и показывает его частями.
export const pageSize = 200;

// Запрос фильтра: пробелы по краям поиска не часть, внутренние — часть имени.
export function needle(query: string): string {
  return query.trim().toLowerCase();
}

// Подстрока имени без учёта регистра. Пустой запрос подходит всем.
export function matches(name: string, query: string): boolean {
  return !query || name.toLowerCase().includes(query);
}

// Фильтр действует вместе с показом скрытых файлов: выключенный глаз скрывает
// точечные имена, даже когда они подходят под запрос. Порядок каталога сохраняется.
export function filterEntries(entries: readonly RemoteEntry[], query: string, hidden: boolean): RemoteEntry[] {
  const wanted = needle(query);
  return entries.filter(e => (hidden || !e.name.startsWith('.')) && matches(e.name, wanted));
}

export type ListingView = {
  shown: RemoteEntry[];
  total: number;
  selected: RemoteEntry | undefined;
  empty: string;
};

// Что показывает панель: страница фильтра, выделение и текст пустого списка.
// Выделение живёт, только пока запись видна: скрытая фильтром, глазом или другой
// страницей запись не остаётся адресатом «Скачать» и действий строки.
export function listingView(
  entries: readonly RemoteEntry[], chosen: RemoteEntry | undefined, query: string, hidden: boolean, page: number
): ListingView {
  const filtered = filterEntries(entries, query, hidden);
  const shown = filtered.slice(page * pageSize, (page + 1) * pageSize);
  let empty = '';
  if (!shown.length && !filtered.length) {
    const wanted = needle(query);
    if (!entries.length) empty = 'Папка пуста';
    else if (!wanted) empty = 'В папке только скрытые файлы';
    else if (entries.some(e => matches(e.name, wanted))) empty = 'Подходят только скрытые файлы';
    else empty = 'Ничего не найдено';
  }
  return { shown, total: filtered.length, selected: shown.find(e => e === chosen), empty };
}

// Полный путь объекта каталога: путь из RealPath всегда абсолютный, корень — «/».
export function joinPath(dir: string, name: string): string {
  return (dir === '/' ? '' : dir.replace(/\/+$/, '')) + '/' + name;
}

export type Bookmark = { id: number; profileId: number; path: string };
export type BookmarkAction =
  | { action: 'list'; profileId: number }
  | { action: 'save'; profileId: number; path: string }
  | { action: 'delete'; profileId: number; id: number };

// Закладка — папка с абсолютным путём. Относительный путь панель не предлагает.
export function isAbsolute(path: string): boolean {
  return path.startsWith('/');
}

const pathKey = (path: string) => path.toLowerCase();

// По возрастанию пути без учёта регистра, как имена в каталоге; при равенстве — по id.
export function sortBookmarks(items: readonly Bookmark[]): Bookmark[] {
  return [...items].sort((a, b) =>
    pathKey(a.path) < pathKey(b.path) ? -1 : pathKey(a.path) > pathKey(b.path) ? 1 : a.id - b.id);
}

// Ответ RPC становится списком профиля: записи с положительным целым id и непустым
// путём, без повторов пути и id (по ним строки списка), в порядке sortBookmarks.
export function toBookmarks(data: unknown, owner?: number): Bookmark[] {
  const raw = (data as { items?: unknown } | null | undefined)?.items;
  if (!Array.isArray(raw)) return [];
  const paths = new Set<string>(), ids = new Set<number>();
  const items: Bookmark[] = [];
  for (const record of raw) {
    const row = (record ?? {}) as Partial<Bookmark>;
    const id = row.id;
    if (typeof id !== 'number' || !Number.isSafeInteger(id) || id <= 0) continue;
    if (owner !== undefined && row.profileId !== owner) continue;
    if (typeof row.path !== 'string' || !isAbsolute(row.path) || paths.has(row.path) || ids.has(id)) continue;
    paths.add(row.path);
    ids.add(id);
    items.push({ id, profileId: typeof row.profileId === 'number' ? row.profileId : 0, path: row.path });
  }
  return sortBookmarks(items);
}

export function hasBookmark(items: readonly Bookmark[], path: string): boolean {
  return items.some(item => item.path === path);
}

// Текст отказа RPC. TypeError остаётся за кадром: так проявляется недоступный
// runtime Wails, пользователю достаточно общего сообщения.
export function failureText(e: unknown, fallback = 'База подключений недоступна.'): string {
  return e instanceof Error && e.name !== 'TypeError' && e.message.trim() ? e.message : fallback;
}

export type BookmarkPhase = 'closed' | 'loading' | 'ready' | 'failed';
export type BookmarkView = {
  phase: BookmarkPhase;
  // Закладки профиля; пусты, пока список закрыт или загружается.
  items: Bookmark[];
  // Открытая папка уже в закладках.
  current: boolean;
  // Какой запрос отправлен и ещё не получил ответ.
  working: '' | 'save' | 'delete';
  // Закладка, для которой задан вопрос об удалении.
  removing: number | null;
  // Итог последнего добавления или удаления.
  message: string;
  error: string;
};

export type BookmarksOptions = {
  request: (action: BookmarkAction) => Promise<unknown>;
  // Сообщение для панели, когда список к моменту ответа уже закрыт.
  notify?: (text: string, failed: boolean) => void;
};

export type Bookmarks = {
  readonly view: BookmarkView;
  subscribe(listener: (view: BookmarkView) => void): () => void;
  context(change: { profileId?: number; path?: string; busy?: boolean }): void;
  show(): void;
  hide(): void;
  retry(): void;
  add(): boolean;
  askRemove(id: number): void;
  cancelRemove(): void;
  remove(id: number): boolean;
  // Явный переход: называет каталог закладки, если сейчас можно его открыть.
  go(id: number): string | undefined;
  dispose(): void;
};

// Закладки одной файловой панели. Ответы RPC приходят позже событий интерфейса,
// поэтому каждый запрос помнит момент отправки: список применяется, только пока
// он открыт для того же профиля, результат изменения — только пока профиль тот же.
// Ни один ответ сам не открывает каталог: go() лишь возвращает путь.
export function createBookmarks(options: BookmarksOptions): Bookmarks {
  let view: BookmarkView = { phase: 'closed', items: [], current: false, working: '', removing: null, message: '', error: '' };
  const listeners = new Set<(view: BookmarkView) => void>();
  let profileId = 0, path = '', busy = false;
  // opening растёт при каждом открытии, закрытии и смене профиля, changes — после
  // каждого выполненного добавления или удаления.
  let opening = 0, changes = 0, generation = 0, alive = true;

  function apply(patch: Partial<Omit<BookmarkView, 'current'>>) {
    const items = patch.items ?? view.items;
    view = { ...view, ...patch, current: hasBookmark(items, path) };
    for (const listener of [...listeners]) listener(view);
  }
  // Список актуален, пока открыт тот же профиль и с момента отправки ничего не изменилось.
  const opened = (stamp: number, owner: number) => alive && stamp === opening && profileId === owner;
  const owned = (stamp: number) => alive && generation === stamp;
  const listed = (data: unknown) => Array.isArray((data as { items?: unknown } | null | undefined)?.items);
  // После изменения список остаётся открытым, даже если чтение ещё шло.
  const settled = (data: unknown): BookmarkPhase =>
    listed(data) && (view.phase === 'loading' || view.phase === 'failed') ? 'ready' : view.phase;
  const report = (text: string, failed: boolean) => {
    if (view.phase === 'closed') options.notify?.(text, failed);
  };

  function load(): void {
    const owner = profileId, stamp = opening, seen = changes;
    void (async () => {
      let data: unknown;
      try {
        data = await options.request({ action: 'list', profileId: owner });
      } catch (e) {
        if (opened(stamp, owner)) apply({ phase: 'failed', error: failureText(e) });
        return;
      }
      if (!opened(stamp, owner)) return;
      // Ответ старее выполненного изменения: читаем ещё раз, а не показываем устаревшее.
      if (seen !== changes) return load();
      apply({ phase: 'ready', items: toBookmarks(data, owner), error: '' });
    })();
  }

  function show(): void {
    if (!alive) return;
    const owner = profileId;
    opening++;
    apply({ phase: owner > 0 ? 'loading' : 'ready', items: [], removing: null, message: '', error: '' });
    if (owner > 0) load();
  }

  function hide(): void {
    if (!alive || view.phase === 'closed') return;
    opening++;
    apply({ phase: 'closed', items: [], removing: null, message: '', error: '' });
  }

  function context(change: { profileId?: number; path?: string; busy?: boolean }): void {
    if (!alive) return;
    const owner = profileId;
    profileId = change.profileId ?? profileId;
    path = change.path ?? path;
    busy = change.busy ?? busy;
    if (profileId === owner) { apply({}); return; }
    generation++;
    // Другой профиль: его список читается заново, а запросы прежнего профиля
    // больше ничего не значат. Каталог при этом не открывается.
    opening++;
    apply({ items: [], working: '', removing: null, message: '', error: '' });
    if (view.phase !== 'closed') show();
  }

  // Одна отправка на действие: пока идёт запись, другое изменение не отправляется,
  // повторных отправок нет.
  function change(action: BookmarkAction, working: 'save' | 'delete', done: (data: unknown) => Partial<BookmarkView>) {
    const stamp = generation;
    apply({ working, removing: null, message: '', error: '' });
    void (async () => {
      try {
        const data = await options.request(action);
        if (!owned(stamp)) return;
        changes++;
        const result = done(data);
        // Закрытый список не заполняется: панель получает только итог действия.
        if (view.phase === 'closed') apply({ working: '' });
        else apply({ working: '', ...result });
        report(result.message ?? '', false);
      } catch (e) {
        if (!owned(stamp)) return;
        const text = `${working === 'save' ? 'Не удалось добавить' : 'Не удалось удалить'} закладку: ${failureText(e)}`;
        if (view.phase === 'closed') apply({ working: '' });
        else apply({ working: '', error: text });
        report(text, true);
      }
    })();
  }

  function add(): boolean {
    const owner = profileId, target = path;
    if (!alive || owner <= 0 || !isAbsolute(target) || view.working || view.current) return false;
    change({ action: 'save', profileId: owner, path: target }, 'save', data => {
      const id = (data as { savedId?: unknown } | null | undefined)?.savedId;
      const added: Bookmark = { id: typeof id === 'number' && Number.isSafeInteger(id) && id > 0 ? id : 0, profileId: owner, path: target };
      return {
        phase: settled(data),
        items: listed(data) ? toBookmarks(data, owner)
          : sortBookmarks([...view.items.filter(item => item.path !== target), added]),
        message: `Закладка добавлена: ${target}`
      };
    });
    return true;
  }

  function askRemove(id: number): void {
    if (!alive || view.phase !== 'ready' || view.working || !view.items.some(item => item.id === id && id > 0)) return;
    apply({ removing: id, message: '', error: '' });
  }

  function cancelRemove(): void {
    if (alive && view.removing !== null) apply({ removing: null });
  }

  function remove(id: number): boolean {
    const owner = profileId;
    const target = view.items.find(item => item.id === id)?.path;
    if (!alive || owner <= 0 || !target || view.working || view.removing !== id) return false;
    change({ action: 'delete', profileId: owner, id }, 'delete', data => ({
      phase: settled(data),
      items: listed(data) ? toBookmarks(data, owner) : view.items.filter(item => item.id !== id),
      message: `Закладка удалена: ${target}`
    }));
    return true;
  }

  function go(id: number): string | undefined {
    const item = view.phase === 'ready' ? view.items.find(entry => entry.id === id) : undefined;
    if (!alive || !item || busy) return undefined;
    hide();
    return item.path;
  }

  return {
    get view() { return view; },
    subscribe(listener) {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    context, show, hide, add, askRemove, cancelRemove, remove, go,
    retry() { if (alive && view.phase === 'failed') show(); },
    dispose() { alive = false; opening++; listeners.clear(); }
  };
}
