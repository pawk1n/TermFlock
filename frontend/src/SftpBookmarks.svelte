<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { Star, X } from '@lucide/svelte';
  import { collection } from './collections';
  import { createBookmarks, isAbsolute, type Bookmark, type BookmarkAction } from './sftpBrowser';

  // Список закладок папок одного профиля. Родитель открывает и закрывает его
  // через bind:open, сам открывает каталог по закладке (onGo) и показывает итог
  // действия в своей строке состояния (onNote, onError), если список к моменту
  // ответа уже закрыт. anchor — кнопка «Закладки папок», host — секция панели:
  // список привязан к кнопке и не выходит за пределы панели.
  export let open = false;
  export let profileId = 0;
  export let path = '';
  export let busy = false;
  export let visible = true;
  export let anchor: HTMLButtonElement | undefined;
  export let host: HTMLElement | undefined;
  export let onGo: (dir: string) => void;
  export let onNote: (text: string) => void;
  export let onError: (text: string) => void;

  const bookmarks = createBookmarks({
    request: (action: BookmarkAction) => collection<Bookmark>('bookmarks', action),
    notify: (text, failed) => (failed ? onError : onNote)(text)
  });
  let view = bookmarks.view;
  bookmarks.subscribe(next => { view = next; });
  // Обрыв SSH или закрытие панели уничтожают компонент: поздние ответы RPC
  // не должны менять ничьё состояние.
  onDestroy(() => bookmarks.dispose());

  let root: HTMLDivElement, ask: HTMLDivElement;
  let left = 0, top = 0, width = 0, max = 0;
  let wasOpen = false, wasWorking = '';
  $: removingPath = view.items.find(item => item.id === view.removing)?.path ?? '';
  $: addTitle = !isAbsolute(path) ? 'Папка ещё не открыта'
    : view.current ? 'Эта папка уже в закладках' : 'Добавить открытую папку в закладки';
  $: bookmarks.context({ profileId, path, busy: !!busy });
  // Скрытая панель не держит открытый список.
  $: if (!visible && open) close();
  $: sync(open);
  $: settle(view.working);

  function sync(shown: boolean) {
    if (shown === wasOpen) return;
    wasOpen = shown;
    if (!shown) return bookmarks.hide();
    place();
    bookmarks.show();
    void tick().then(() => root?.focus({ preventScroll: true }));
  }

  // Кнопка вопроса об удалении исчезает вместе с ответом: фокус возвращается в список.
  function settle(working: string) {
    if (wasWorking && !working) void tick().then(() => refocus());
    wasWorking = working;
  }

  function refocus() {
    if (open && root && !root.contains(document.activeElement)) root.focus({ preventScroll: true });
  }

  // При горизонтальном делении под кнопкой может не поместиться даже одна
  // строка. Тогда используем также место над ней в пределах своего терминала.
  function place() {
    if (!anchor || !host) return;
    const button = anchor.getBoundingClientRect(), area = host.getBoundingClientRect();
    if (!area.width || !area.height) return;
    const pane = host.closest('.pane')?.getBoundingClientRect() ?? area;
    width = Math.min(360, area.width - 8);
    left = Math.max(4, Math.min(button.left - area.left, area.width - width - 4));
    max = Math.min(Math.max(180, area.bottom - button.bottom - 8), area.bottom - pane.top - 12);
    top = Math.min(button.bottom - area.top + 4, area.height - max - 4);
  }

  function trackSize(node: HTMLElement) {
    const observer = new ResizeObserver(place);
    if (host) observer.observe(host);
    if (anchor) observer.observe(anchor);
    const pane = node.closest('.pane');
    if (pane) observer.observe(pane);
    return { destroy: () => observer.disconnect() };
  }

  function close(restore = false) {
    open = false;
    if (restore) anchor?.focus({ preventScroll: true });
  }

  // Переход — только нажатие на закладку; панель сама проверяет занятость SFTP.
  function choose(item: Bookmark) {
    const dir = bookmarks.go(item.id);
    if (dir === undefined) return;
    close(true);
    onGo(dir);
  }

  function askRemove(item: Bookmark) {
    bookmarks.askRemove(item.id);
    void tick().then(() => ask?.focus({ preventScroll: true }));
  }

  function focusRemove(id: number) {
    root?.querySelector<HTMLButtonElement>(`[data-remove="${id}"]`)?.focus({ preventScroll: true });
  }

  function cancelRemove() {
    const id = view.removing;
    bookmarks.cancelRemove();
    if (id !== null) focusRemove(id);
  }

  function confirmRemove() {
    const id = view.removing;
    if (id !== null) bookmarks.remove(id);
  }

  function key(e: KeyboardEvent) {
    if (view.phase === 'closed' || e.isComposing) return;
    const inside = !!root && root.contains(document.activeElement);
    if (e.key === 'Escape') {
      // Esc сначала снимает вопрос об удалении и только затем закрывает список.
      e.preventDefault();
      e.stopPropagation();
      if (inside && view.removing !== null) cancelRemove();
      else close(inside);
    } else if (e.key === 'Tab' && inside) {
      close(true); // Tab продолжается от кнопки «Закладки папок»
    } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && inside && root) {
      const rows = [...root.querySelectorAll<HTMLButtonElement>('[data-go]:enabled')];
      if (!rows.length) return;
      const index = rows.findIndex(row => row === document.activeElement);
      const next = e.key === 'ArrowDown' ? (index + 1) % rows.length : index <= 0 ? rows.length - 1 : index - 1;
      rows[next].focus();
      e.preventDefault();
      e.stopPropagation();
    }
  }

  // Щелчок мимо списка закрывает его; сама кнопка продолжает работать как переключатель.
  function press(e: PointerEvent) {
    if (view.phase === 'closed') return;
    const target = e.target;
    if (target instanceof Node && (root?.contains(target) || anchor?.contains(target))) return;
    close(false);
  }
</script>

<svelte:window onkeydown={key} onpointerdown={press} onblur={() => close(false)}
  onresize={() => { if (open) place(); }} />

{#if view.phase !== 'closed'}
  <div class="popup" role="dialog" aria-label="Закладки папок" tabindex="-1" bind:this={root} use:trackSize
    style="left:{left}px; top:{top}px; width:{width}px; max-height:{max}px"
    oncontextmenu={e => e.preventDefault()}>
    <div class="head">
      <strong>Закладки папок</strong>
      {#if profileId > 0}
        <button class="add" disabled={!isAbsolute(path) || view.current || !!view.working} title={addTitle}
          onclick={() => bookmarks.add()}>
          <Star size={13}/>{view.working === 'save' ? 'Сохранение…' : view.current ? 'Уже в закладках' : 'Добавить папку'}
        </button>
      {/if}
    </div>
    {#if profileId <= 0}
      <p class="hint">Закладки доступны только для сохранённых серверов. Сохраните сервер, чтобы добавлять папки.</p>
    {:else if view.phase === 'loading'}
      <p class="hint" role="status">Загрузка закладок…</p>
    {:else if view.phase === 'failed'}
      {#if view.message}<p class="status" role="status">{view.message}</p>{/if}
      <p class="error" role="alert">Не удалось загрузить закладки: {view.error}</p>
      <button class="retry" onclick={() => bookmarks.retry()}>Повторить</button>
    {:else}
      <ul aria-label="Сохранённые папки" aria-busy={!!view.working}>
        {#each view.items as item (item.id)}
          <li class:current={item.path === path} class:removing={view.removing === item.id}>
            <button class="go" data-go disabled={busy}
              title={busy ? 'Дождитесь завершения операции SFTP' : (item.path === path ? 'Текущая папка: ' : 'Перейти: ') + item.path}
              onclick={() => choose(item)}>
              <bdi class="truncate">{item.path}</bdi>
            </button>
            <button class="remove" data-remove={item.id} aria-label={'Удалить закладку ' + item.path} title="Удалить закладку"
              disabled={!!view.working || item.id <= 0} onclick={() => askRemove(item)}><X size={13}/></button>
          </li>
        {:else}
          <li class="hint">Закладок пока нет.</li>
        {/each}
      </ul>
      {#if view.removing !== null}
        <div class="ask" tabindex="-1" bind:this={ask}>
          <span class="truncate" title={removingPath}>Удалить закладку {removingPath}?</span>
          <button disabled={view.working === 'delete'} onclick={cancelRemove}>Отмена</button>
          <button class="danger" disabled={view.working === 'delete'} onclick={confirmRemove}>
            {view.working === 'delete' ? 'Удаление…' : 'Удалить'}
          </button>
        </div>
      {/if}
      {#if view.message}<p class="status" role="status">{view.message}</p>{/if}
      {#if view.error}<p class="error" role="alert">{view.error}</p>{/if}
      {#if busy}<p class="hint">Дождитесь завершения операции SFTP, чтобы перейти по закладке.</p>{/if}
    {/if}
  </div>
{/if}

<style>
  .popup {
    position: absolute;
    z-index: 20;
    display: flex;
    flex-direction: column;
    min-height: 0;
    padding: 5px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--bg-panel);
    color: var(--fg);
    box-shadow: 0 3px 10px #0004, 0 12px 32px #0006;
    font-size: 13px;
    overflow: auto;
  }
  .popup:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  .head { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; flex: none; padding: 2px 4px 5px; }
  .head strong { flex: 1 1 auto; min-width: 0; font-size: 13px; color: var(--fg); }
  .add { flex: none; height: 26px; padding: 0 8px; gap: 5px; font-size: 12px; }
  ul { flex: 1 1 auto; min-height: 30px; margin: 0; padding: 0; list-style: none; overflow-y: auto; scrollbar-width: thin; }
  li { display: flex; align-items: center; gap: 2px; flex: none; border-radius: 5px; }
  li.hint { margin: 0; padding: 6px 8px; }
  li.current .go { color: var(--accent); }
  li.removing { background: var(--error-bg, #301c24); }
  .go {
    flex: 1;
    min-width: 0;
    justify-content: start;
    height: 28px;
    padding: 0 7px;
    border: none;
    background: transparent;
    color: var(--fg);
    font: 12px Consolas, monospace;
  }
  .go:enabled:hover { background: var(--hover, #20323d); }
  .go:focus-visible { outline-offset: -2px; }
  .remove {
    width: 24px;
    height: 24px;
    flex: none;
    padding: 0;
    border: none;
    background: transparent;
    color: var(--muted);
  }
  .remove:not(:disabled):hover { background: var(--hover, #20323d); color: var(--failure, #fe8f8f); }
  .ask {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: none;
    margin-top: 4px;
    padding: 4px;
    border-radius: 5px;
    background: var(--error-bg, #301c24);
    color: var(--error-fg, #ffbaba);
    font-size: 12px;
  }
  .ask span { flex: 1; min-width: 0; }
  .ask button { height: 26px; padding: 0 8px; font-size: 12px; flex: none; }
  .popup .hint, .popup .status, .popup .error { flex: none; margin: 4px 0 0; font-size: 12px; }
  .popup .error { padding: 6px 8px; border-radius: 5px; }
  .status { color: var(--accent); }
  .retry { align-self: flex-start; flex: none; height: 26px; margin-top: 6px; padding: 0 8px; font-size: 12px; }
</style>
