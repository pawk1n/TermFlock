<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    ArrowUp, ChevronLeft, ChevronRight, Copy, Download, Ellipsis, Eye, EyeOff, File, Folder,
    FolderOpen, FolderPlus, House, Link, Maximize2, Minimize2, Pencil, RefreshCw, Search, Star, Trash2, Upload, X
  } from '@lucide/svelte';
  import ContextMenu, { type MenuItem } from './ContextMenu.svelte';
  import { control, type FileEvent, type RemoteEntry } from './stream';
  import { filterEntries, joinPath, listingView, pageSize } from './sftpBrowser';
  import SftpBookmarks from './SftpBookmarks.svelte';

  export let stream: WebSocket;
  // ID сохранённого профиля (0 — разовое подключение): только у него бывают
  // постоянные закладки папок.
  export let profileId: number = 0;
  export let visible: boolean;
  export let transferring: boolean;
  export let onHide: () => void;

  type Edit = 'mkdir' | 'rename' | 'remove';
  type Action = Edit | 'list' | 'download' | 'upload';
  const labels = {
    mkdir: 'Новая папка', rename: 'Переименовать', remove: 'Удалить', list: 'Чтение каталога',
    download: 'Скачивание', upload: 'Загрузка на сервер'
  };
  const date = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short' });
  let path = '', address = '', editingPath = false, query = '';
  let entries: RemoteEntry[] = [];
  // Выделение хранится отдельно от того, что видит пользователь: selected ниже —
  // выделенная запись, но только пока она видна на текущей странице фильтра.
  let chosen: RemoteEntry | undefined;
  let hiddenFiles = false, expanded = false, bookmarksOpen = false;
  let page = 0, sequence = 0;
  let busy: Action | '' = '';
  let error = '', note = '', cancelling = false;
  let progress: Extract<FileEvent, {type: 'sftpProgress'}> | undefined;
  let menu: ContextMenu, dialog: HTMLDialogElement, list: HTMLDivElement, panel: HTMLElement;
  let bookmarkButton: HTMLButtonElement;
  let nameInput: HTMLInputElement, pathInput: HTMLInputElement;
  let edit: Edit = 'mkdir', name = '', original = '';

  $: view = listingView(entries, chosen, query, hiddenFiles, page);
  $: shown = view.shown;
  $: selected = view.selected;
  $: parts = path.split('/').filter(Boolean);
  $: transferring = busy === 'upload' || busy === 'download';
  $: if (!visible) { menu?.close(); bookmarksOpen = false; }

  onMount(() => request('list'));

  function bytes(value: number) {
    const unit = Math.max(0, Math.min(4, Math.floor(Math.log2(value || 1) / 10)));
    return (value / 1024**unit).toLocaleString('ru-RU', { maximumFractionDigits: 1 }) +
      ' ' + ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'][unit];
  }

  function request(action: Action, dir = path, name = '', newName = '') {
    if (busy) return;
    editingPath = false;
    error = note = '';
    cancelling = false;
    progress = undefined;
    busy = action;
    control(stream, { type: 'sftp', request: { id: ++sequence, action, dir, name, newName } });
  }

  function cancel() {
    cancelling = true;
    control(stream, { type: 'sftp', request: { id: sequence, action: 'cancel' } });
  }

  export function receive(event: FileEvent) {
    if (!busy || event.id !== sequence) return;
    if (event.type === 'sftpProgress') {
      progress = event;
      return;
    }
    const action = busy;
    busy = '';
    if (event.cancelled) {
      note = 'Передача отменена';
    } else if (event.error) {
      error = event.error;
    } else if (event.listing) {
      // Другой каталог начинается без фильтра и выделения; обновление того же
      // каталога (обновить, создать, переименовать) фильтр сохраняет.
      if (path !== event.listing.path) { query = ''; resetPage(); }
      path = event.listing.path;
      entries = event.listing.entries;
      if (event.listing.skipped) note = `Пропущено объектов с неподдерживаемыми именами: ${event.listing.skipped}`;
      chosen = entries.find(e => e.name === chosen?.name);
      if (page * pageSize >= filterEntries(entries, query, hiddenFiles).length) resetPage();
    } else if (action === 'download') {
      note = 'Файл скачан';
    } else {
      request('list');
      if (action === 'upload') note = 'Файл загружен на сервер';
    }
  }

  function resetPage(next = 0) {
    chosen = undefined;
    page = next;
    list.scrollTop = 0;
  }

  function open(entry: RemoteEntry) {
    if (entry.kind === 'file') request('download', path, entry.name);
    if (entry.kind === 'dir' || entry.kind === 'link') request('list', joinPath(path, entry.name));
  }

  // Фильтр показывает результат с первой страницы и без прежнего выделения.
  function clearFilter() {
    query = '';
    resetPage();
  }

  // Esc в поле фильтра снимает фильтр и остаётся в панели: ни он, ни ввод и
  // вставка в поле не уходят в терминал. Ввод обрабатывает сам <input>.
  function filterKey(e: KeyboardEvent) {
    if (e.key !== 'Escape' || e.isComposing) return;
    e.preventDefault();
    e.stopPropagation();
    clearFilter();
  }

  // Полный путь уходит только в буфер обмена: на сервер ничего не отправляется.
  function copyPath(entry: RemoteEntry) {
    const full = joinPath(path, entry.name);
    const fail = () => { error = 'Не удалось скопировать путь. Буфер обмена недоступен.'; note = ''; };
    if (!navigator.clipboard?.writeText) return fail();
    navigator.clipboard.writeText(full).then(
      () => { note = `Полный путь скопирован: ${full}`; error = ''; },
      fail);
  }

  // Переход по закладке — явное действие; request сам отказывает во время операции SFTP.
  function openBookmark(dir: string) {
    request('list', dir);
  }

  async function enterPath() {
    address = path;
    editingPath = true;
    await tick();
    pathInput?.select();
  }

  async function prompt(action: Edit, entry?: RemoteEntry) {
    edit = action;
    original = name = entry?.name ?? '';
    await tick();
    dialog.showModal();
    if (action !== 'remove') nameInput.select();
  }

  function submit(e: SubmitEvent) {
    e.preventDefault();
    dialog.close();
    request(edit, path, edit === 'mkdir' ? name : original, name);
  }

  function context(e: MouseEvent, entry: RemoteEntry) {
    e.preventDefault();
    if (busy) return;
    chosen = entry;
    const items: MenuItem[] = [];
    if (entry.kind === 'file') items.push({ label: 'Скачать…', icon: Download, action: () => open(entry) });
    if (entry.kind === 'dir' || entry.kind === 'link') {
      items.push({ label: 'Открыть как папку', icon: FolderOpen, action: () => open(entry) });
    }
    items.push(
      { label: 'Копировать полный путь', icon: Copy, action: () => copyPath(entry) },
      { label: labels.rename, icon: Pencil, action: () => prompt('rename', entry) },
      { divider: true },
      { label: labels.remove, icon: Trash2, danger: true, action: () => prompt('remove', entry) }
    );
    menu.open(e, items);
  }
</script>

<section class="sftp" class:expanded hidden={!visible} aria-label="Файлы SFTP" bind:this={panel}>
  <div class="bar">
    <strong><FolderOpen size={16}/>Файлы SFTP</strong>
    <button class="icon" disabled={!!busy} title="Домашняя папка" aria-label="Домашняя папка" onclick={() => request('list','')}><House size={15}/></button>
    <button class="icon" disabled={!!busy || !parts.length} title="На уровень выше" aria-label="На уровень выше"
      onclick={() => request('list','/' + parts.slice(0,-1).join('/'))}><ArrowUp size={16}/></button>
    <button class="icon" disabled={!!busy} title="Обновить" aria-label="Обновить" onclick={() => request('list')}><RefreshCw size={15}/></button>
    {#if editingPath}
      <form class="path" onsubmit={e => { e.preventDefault(); request('list', address); }}>
        <input bind:this={pathInput} bind:value={address} aria-label="Путь на сервере" spellcheck="false" autocomplete="off"
          onblur={() => editingPath = false} onkeydown={e => { if (e.key === 'Escape') editingPath = false; }}/>
      </form>
    {:else}
      <div class="path">
        <div class="crumbs">
          <button disabled={!!busy} onclick={() => request('list','/')}>/</button>
          {#each parts as part, i}
            <ChevronRight size={12}/>
            <button disabled={!!busy} title={part} onclick={() => request('list','/' + parts.slice(0,i+1).join('/'))}>
              <bdi class="truncate">{part}</bdi>
            </button>
          {/each}
        </div>
        <button class="icon" bind:this={bookmarkButton} title="Закладки папок" aria-label="Закладки папок"
          aria-haspopup="dialog" aria-expanded={bookmarksOpen} onclick={() => bookmarksOpen = !bookmarksOpen}><Star size={14}/></button>
        <button class="icon" title="Ввести путь" aria-label="Ввести путь" disabled={!!busy} onclick={enterPath}><Pencil size={13}/></button>
      </div>
    {/if}
    <div class="tail">
      <button class="icon" title="Скрытые файлы" aria-label="Скрытые файлы" aria-pressed={hiddenFiles}
        onclick={() => { hiddenFiles = !hiddenFiles; resetPage(); }}>
        {#if hiddenFiles}<Eye size={16}/>{:else}<EyeOff size={16}/>{/if}
      </button>
      <button class="icon" title="Новая папка" aria-label="Новая папка" disabled={!!busy || !path} onclick={() => prompt('mkdir')}><FolderPlus size={16}/></button>
      <button class="transfer" title="Загрузить на сервер" aria-label="Загрузить на сервер" disabled={!!busy || !path}
        onclick={() => request('upload')}><Upload size={15}/><span>Загрузить</span></button>
      <button class="transfer" title="Скачать выбранный файл" aria-label="Скачать" disabled={!!busy || selected?.kind !== 'file'}
        onclick={() => selected && open(selected)}><Download size={15}/><span>Скачать</span></button>
      <button class="icon" title="Изменить высоту" aria-label="Изменить высоту" aria-pressed={expanded} onclick={() => expanded = !expanded}>
        {#if expanded}<Minimize2 size={15}/>{:else}<Maximize2 size={15}/>{/if}
      </button>
      <button class="icon" title="Свернуть SFTP" aria-label="Свернуть SFTP" onclick={onHide}><X size={17}/></button>
    </div>
  </div>
  {#if busy || error || note}
    <div class="info" class:failed={!!error} role="status">
      {#if busy}
        <span class="truncate">{labels[busy]}… {progress?.name ?? ''}</span>
        {#if transferring}
          {#if progress}
            <progress value={progress.done} max={progress.total || 1} aria-label="Ход передачи"></progress>
            <span>{bytes(progress.done)} / {bytes(progress.total)}</span>
          {/if}
          <button disabled={cancelling} onclick={cancel}>{cancelling ? 'Отмена…' : 'Отменить'}</button>
        {/if}
      {:else}
        <span>{error || note}</span>
        <button class="icon" aria-label="Скрыть сообщение" onclick={() => error = note = ''}><X size={14}/></button>
      {/if}
    </div>
  {/if}
  <div class="listing" bind:this={list} aria-busy={!!busy}>
    <div class="grid columns">
      <div class="filter">
        <Search size={13}/>
        <input value={query} aria-label="Фильтр по имени" placeholder="Фильтр по имени" spellcheck="false" autocomplete="off"
          oninput={e => { query = e.currentTarget.value; resetPage(); }} onkeydown={filterKey} onpaste={e => e.stopPropagation()}/>
        {#if query}
          <button class="icon" title="Очистить фильтр" aria-label="Очистить фильтр" onclick={clearFilter}><X size={12}/></button>
        {/if}
      </div>
      <span>Размер</span><span class="modified">Изменён</span><span class="mode">Права</span><span class="owner">UID:GID</span>
    </div>
    {#each shown as entry}
      <div class="grid item" class:chosen={entry === selected} role="group" oncontextmenu={e => context(e, entry)}>
        <button class="entry" title={entry.name} disabled={!!busy}
          onclick={e => { chosen = entry; if (e.detail === 0) open(entry); }}
          ondblclick={() => open(entry)}>
          {#if entry.kind === 'dir'}<Folder size={15} color="#dfad60" fill="#dfad60"/>
          {:else if entry.kind === 'link'}<Link size={14} color="#a899f9"/>
          {:else}<File size={14} color="#90acc1"/>{/if}
          <bdi class="truncate">{entry.name}</bdi>
        </button>
        <span>{entry.kind === 'file' ? bytes(entry.size) : '—'}</span>
        <span class="modified">{entry.mtime ? date.format(entry.mtime * 1000) : '—'}</span>
        <code class="mode">{entry.mode}</code>
        <span class="owner truncate">{entry.owner}</span>
        <button class="icon more" aria-label={'Действия: ' + entry.name} disabled={!!busy} onclick={e => context(e, entry)}><Ellipsis size={16}/></button>
      </div>
    {:else}
      {#if path && !busy}
        <div class="empty">{view.empty}</div>
      {/if}
    {/each}
  </div>
  {#if view.total > pageSize}
    <div class="pages">
      <button class="icon" aria-label="Назад" disabled={!page} onclick={() => resetPage(page - 1)}><ChevronLeft size={14}/></button>
      {page * pageSize + 1}–{page * pageSize + shown.length} из {view.total}
      <button class="icon" aria-label="Далее" disabled={(page + 1) * pageSize >= view.total} onclick={() => resetPage(page + 1)}><ChevronRight size={14}/></button>
    </div>
  {/if}
  <SftpBookmarks bind:open={bookmarksOpen} {profileId} path={path} busy={!!busy} {visible} anchor={bookmarkButton} host={panel}
    onGo={openBookmark} onNote={text => note = text} onError={text => error = text}/>
</section>

<ContextMenu bind:this={menu}/>
<dialog bind:this={dialog} aria-label={labels[edit]}>
  <form onsubmit={submit}>
    <h2>{labels[edit]}{edit === 'remove' ? '?' : ''}</h2>
    <code><bdi>{original ? joinPath(path, original) : path}</bdi></code>
    {#if edit === 'remove'}
      <p>Удалить с сервера без корзины? Папку можно удалить только пустой.</p>
    {:else}
      <label>Имя<input required bind:this={nameInput} bind:value={name} spellcheck="false" autocomplete="off"/></label>
    {/if}
    <div class="actions">
      <button type="button" onclick={() => dialog.close()}>Отмена</button>
      <button class={edit === 'remove' ? 'danger' : 'primary'}
        disabled={edit !== 'remove' && (!name || name === original || /[\\/]/.test(name) || name === '.' || name === '..')}>
        {edit === 'mkdir' ? 'Создать' : labels[edit]}
      </button>
    </div>
  </form>
</dialog>

<style>
  .sftp {
    flex: 0 1 38%; min-height: min(165px, 46%); display: flex; flex-direction: column; container-type: inline-size;
    position: relative; border-top: 1px solid var(--edge); background: var(--strip); font-size: 13px; color: var(--muted);
  }
  .sftp.expanded { flex-basis: 70%; }
  .bar, .info, .path, .crumbs, .pages, strong { display: flex; align-items: center; min-width: 0; }
  .bar { flex: none; height: 42px; padding: 0 10px 0 16px; gap: 3px; border-bottom: 1px solid var(--border); }
  .tail, .filter { display: flex; align-items: center; gap: 2px; }
  .tail { flex: none; }
  .filter { min-width: 0; margin-right: 6px; padding-left: 4px; border-radius: 4px; background: var(--field); }
  .filter:focus-within { box-shadow: inset 0 0 0 1px var(--accent); }
  .filter input { height: 24px; background: transparent; border: none; outline: none; font-size: 12px; padding: 0 4px; }
  .filter input::placeholder { color: var(--muted); }
  .filter button.icon { width: 22px; height: 22px; }
  strong { flex: none; font-weight: 600; color: var(--fg); gap: 8px; margin-right: 6px; padding-right: 12px; border-right: 1px solid var(--border); }
  strong :global(svg), .transfer :global(svg), .bar button[aria-pressed=true] { color: var(--accent); }
  .sftp button { border: none; background: transparent; font-size: 13px; height: 28px; }
  .sftp button:enabled:hover { background: var(--hover); color: var(--strong); }
  .path { flex: 1; margin-inline: 6px; }
  .path input { height: 27px; font: 13px Consolas, monospace; }
  .crumbs { overflow: hidden; justify-content: end; }
  .crumbs button { flex: none; max-width: 160px; padding: 0 5px; color: var(--secondary); }
  .crumbs button:last-child { color: var(--fg); font-weight: 600; max-width: 100%; }
  .crumbs button:focus-visible { outline-offset: -2px; }
  .transfer { padding: 0 7px; }
  .info, .pages { flex: none; gap: 10px; padding: 3px 14px; min-height: 32px; color: var(--accent); background: var(--selected); }
  .info span:first-child { flex: 1; overflow-wrap: anywhere; max-height: 56px; overflow-y: auto; }
  .info.failed { background: var(--error-bg); color: var(--error-fg); }
  .pages { justify-content: center; background: var(--bg-panel); color: var(--muted); padding: 0; }
  progress { width: 20%; height: 8px; accent-color: var(--accent); }
  .listing { overflow: auto; flex: 1; scrollbar-width: thin; font-variant-numeric: tabular-nums; }
  .grid { display: grid; grid-template-columns: minmax(0, 1fr) 13% 18% 15% 12% 26px; align-items: center; padding: 0 10px 0 16px; min-height: 33px; }
  .columns { background: var(--surface); position: sticky; top: 0; z-index: 1; font-size: 12px; min-height: 29px; border-bottom: 1px solid var(--border); }
  .item { color: var(--secondary); font-size: 12px; }
  .item:hover, .item:focus-within { background: var(--hover); }
  .item.chosen { background: var(--selected); box-shadow: inset 2px 0 var(--accent); }
  .sftp .entry { min-width: 0; justify-content: start; padding: 0 10px 0 0; text-align: left; height: 33px; outline-offset: -2px; }
  .sftp .entry:hover { background: transparent; }
  .item code { color: inherit; font-size: 12px; }
  dialog label { margin-top: 16px; }
  @container (max-width: 780px) {
    .transfer span, .owner { display: none; }
    .grid { grid-template-columns: minmax(0,1fr) 90px 124px 94px 26px; }
  }
  @container (max-width: 625px) {
    .bar { padding-inline: 6px; gap: 0; }
    strong, .mode { display: none; }
    .grid { grid-template-columns: minmax(0,1fr) 80px 114px 26px; }
  }
  @container (max-width: 400px) {
    .tail { gap: 0; }
    .modified { display: none; }
    .grid { grid-template-columns: minmax(0,1fr) 74px 26px; padding-inline: 8px; }
    .bar { padding-inline: 3px; }
    .bar button.icon, .bar .transfer { width: 24px; padding: 0; }
    .path { margin-inline: 1px; }
    .info { padding-inline: 5px; gap: 4px; font-size: 11px; }
    .info button { padding-inline: 4px; }
  }
  @container pane (max-height: 360px) {
    .sftp { min-height: min(100px, 60%); }
    .bar, .info { height: 30px; min-height: 30px; }
    .grid { min-height: 24px; }
  }
</style>
