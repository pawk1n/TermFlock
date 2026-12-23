<script lang="ts">
  import { ChevronDown, ChevronRight, Folder as FolderIcon, FolderInput, FolderPlus, History,
    House, Keyboard, LayoutDashboard, Moon, PanelsTopLeft, Pencil, Plus, Search, Server, SquareArrowOutUpRight, Sun, SquareTerminal,
    SquareSplitHorizontal, SquareSplitVertical, Star, Trash2, X } from '@lucide/svelte';
  import { blank, endpoint, library, libraryError, matches, refresh, type Folder, type Profile } from './library';
  import ContextMenu, { type MenuItem } from './ContextMenu.svelte';
  import EnvironmentBadge from './EnvironmentBadge.svelte';
  import { folderEnvironment, profileEnvironment, type EnvironmentLabel } from './environment';
  import type { Pane } from './workspace';
  import type { Direction } from './splitLayout';
  import { theme, toggleTheme } from './theme';

  export let visible: boolean;
  export let sessions: readonly Pane[];
  // Метки открытых панелей по ID (из App): список сеансов показывает те же бейджи, что вкладки.
  export let labels: ReadonlyMap<number, EnvironmentLabel | undefined>;
  export let current: number;
  export let connect: (profile: Profile, fresh?: boolean) => void;
  export let canSplit: boolean;
  export let split: (profile: Profile, direction: Direction) => void;
  export let paneMenu: (id: number, e: MouseEvent) => void;
  export let select: (id: number) => void;
  export let edit: (value: Folder | Profile, deleting?: boolean) => void;
  export let help: () => void;
  export let openCommands: () => void;
  export let openLayouts: () => void;
  export let refocus: () => void;
  $: themeLabel = $theme === 'light' ? 'Включить тёмную тему' : 'Включить светлую тему';

  const views = [
    { name: 'Серверы', icon: Server }, { name: 'Избранное', icon: Star },
    { name: 'Недавние', icon: History }, { name: 'Сеансы', icon: PanelsTopLeft }
  ];
  let view = 0, query = '';
  let collapsed = new Set<number>();
  let menu: ContextMenu;
  let treeEl: HTMLElement;
  const DND = 'application/x-termflock-profile';
  let dragId: number | null = null;
  let dropTarget: number | null = null;
  $: active = sessions.filter(p => p.status === 'active');
  $: selected = sessions.find(p => p.id === current);
  $: search = query.trim().toLowerCase();
  $: groups = groupProfiles($library.folders, $library.profiles, view, search);

  // Метка сервера: своя, иначе папки; «Без папки» и поиск не влияют.
  function serverLabel(p: Profile) {
    return profileEnvironment(p, $library.folders);
  }

  // Группа списка — папка с её серверами; редактору нужны только поля папки,
  // иначе переименование или pencil сотрут её метку окружения.
  function folderOf(group: { id: number; name: string; environment?: string; environmentColor?: string }): Folder {
    return { id: group.id, name: group.name, environment: group.environment, environmentColor: group.environmentColor };
  }

  function groupProfiles(folders: Folder[], profiles: Profile[], mode: number, text: string) {
    if (mode) {
      const rows = profiles.filter(p => matches(p, text) && (mode === 1 ? p.favorite : p.lastUsed > 0));
      if (mode === 2) rows.sort((a,b) => b.lastUsed - a.lastUsed);
      return rows.length ? [{ id: 0, name: '', rows }] : [];
    }
    const groups = [...folders, { id: 0, name: '' }].map(folder => ({ ...folder, rows: [] as Profile[] }));
    const byId = new Map(groups.map(g => [g.id, g]));
    for (const p of profiles) {
      const group = byId.get(p.folderId);
      if (group && (matches(p, text) || group.name.toLowerCase().includes(text))) group.rows.push(p);
    }
    return groups.filter(g => g.rows.length || (g.id && g.name.toLowerCase().includes(text)));
  }

  function toggle(id: number) {
    if (collapsed.has(id)) collapsed.delete(id);
    else collapsed.add(id);
    collapsed = new Set(collapsed);
  }

  function show(index: number) {
    visible = true;
    view = index;
    query = '';
  }

  export function reveal(folderId: number) {
    if (collapsed.has(folderId)) toggle(folderId);
    show(0);
  }

  function moveProfile(p: Profile, folderId: number) {
    if (p.folderId === folderId) return;
    if (folderId && collapsed.has(folderId)) toggle(folderId);
    refresh({ action: 'moveProfile', id: p.id, folderId });
  }

  function serverMenu(p: Profile, e: MouseEvent) {
    const entries: MenuItem[] = [
      { label: 'Подключиться в новой вкладке', icon: SquareArrowOutUpRight, action: () => connect(p, true) },
      { label: 'Подключиться справа', icon: SquareSplitHorizontal, disabled: !canSplit, action: () => split(p, 'right') },
      { label: 'Подключиться снизу', icon: SquareSplitVertical, disabled: !canSplit, action: () => split(p, 'down') },
      { label: 'Редактировать', icon: Pencil, action: () => edit(p) },
      { label: p.favorite ? 'Убрать из избранного' : 'В избранное', icon: Star,
        action: () => refresh({ action: 'toggleFavorite', id: p.id }) },
    ];
    if (p.folderId || $library.folders.length) {
      entries.push({ divider: true }, { label: 'Переместить', icon: FolderInput, children: [
        { label: 'Корень', icon: House, disabled: !p.folderId, action: () => moveProfile(p, 0) },
        ...$library.folders.map(f => ({ label: f.name, icon: FolderIcon, disabled: f.id === p.folderId,
          action: () => moveProfile(p, f.id) })),
      ] });
    }
    entries.push({ divider: true }, { label: 'Удалить', icon: Trash2, danger: true, action: () => edit(p, true) });
    menu.open(e, entries);
  }

  function folderMenu(group: { id: number; name: string }, e: MouseEvent) {
    menu.open(e, [
      { label: 'Добавить сервер', icon: Plus, action: () => edit({ ...blank(), folderId: group.id }) },
      { label: 'Переименовать', icon: Pencil, action: () => edit(folderOf(group)) },
      { divider: true },
      { label: 'Удалить', icon: Trash2, danger: true, action: () => edit({ id: group.id, name: group.name }, true) },
    ]);
  }

  function dragStart(e: DragEvent, p: Profile) {
    if (!e.dataTransfer) return;
    e.dataTransfer.setData(DND, String(p.id));
    e.dataTransfer.effectAllowed = 'move';
    dragId = p.id;
  }

  function dropFolder(e: DragEvent): number {
    const group = e.target instanceof Element ? e.target.closest('.group') : null;
    return group ? Number(group.getAttribute('data-folder')) : 0;
  }

  function dragOver(e: DragEvent) {
    if (!e.dataTransfer) return;
    if (dragId == null || !e.dataTransfer.types.includes(DND)) {
      // Refuse foreign drags instead of letting WebView2 navigate on drop.
      e.preventDefault();
      e.dataTransfer.dropEffect = 'none';
      return;
    }
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    dropTarget = dropFolder(e);
  }

  function dragLeave(e: DragEvent) {
    if (e.relatedTarget instanceof Node && treeEl?.contains(e.relatedTarget)) return;
    dropTarget = null;
  }

  function drop(e: DragEvent) {
    if (!e.dataTransfer) return;
    if (dragId == null || !e.dataTransfer.types.includes(DND)) {
      e.preventDefault();
      return;
    }
    e.preventDefault();
    const folderId = dropFolder(e);
    const p = $library.profiles.find(x => x.id === dragId);
    finishDrag();
    if (p) moveProfile(p, folderId);
  }

  function finishDrag() {
    dragId = null;
    dropTarget = null;
  }
</script>

<div class="rail">
  {#each views as entry, index}
    <button class:chosen={visible && view === index} aria-label={entry.name} title={entry.name}
      onclick={() => { if (visible && view === index) visible = false; else show(index); }}>
      <svelte:component this={entry.icon} size={20}/>
    </button>
  {/each}
  <button onclick={openCommands} title="Менеджер команд" aria-label="Менеджер команд"><SquareTerminal size={20}/></button>
  <button onclick={openLayouts} title="Рабочие пространства" aria-label="Рабочие пространства"><LayoutDashboard size={20}/></button>
  <button class="theme" title={themeLabel} aria-label={themeLabel} onclick={() => { toggleTheme(); refocus(); }}>
    {#if $theme === 'light'}<Moon size={20}/>{:else}<Sun size={20}/>{/if}
  </button>
  <button onclick={help} title="Горячие клавиши" aria-label="Горячие клавиши"><Keyboard size={20}/></button>
</div>
<aside hidden={!visible}>
  <div class="sidehead">
    <strong>{views[view].name}</strong>
    {#if view === 0}
      <button class="icon" aria-label="Новая папка" title="Новая папка" onclick={() => edit({ id: 0, name: '' })}><FolderPlus size={17}/></button>
      <button class="icon" aria-label="Добавить сервер" title="Добавить сервер" onclick={() => edit(blank())}><Plus size={19}/></button>
    {/if}
  </div>
  {#if view === 3}
    <div class="tree">
      {#each sessions as pane (pane.id)}
        {@const label = labels.get(pane.id)}
        <button class="row session" class:chosen={current === pane.id} onclick={() => select(pane.id)}
          oncontextmenu={e => paneMenu(pane.id, e)}>
          <i class="indicator" class:connected={pane.status === 'active'} class:pending={pane.pending}
            class:lost={pane.lost} class:failed={pane.error} class:busy={pane.status === 'connecting'}></i>
          {#if label}<EnvironmentBadge {label} />{/if}
          <span class="truncate">{pane.title}</span>
        </button>
      {/each}
    </div>
  {:else}
    <div class="search">
      <Search size={16}/><input placeholder="Поиск по серверам" aria-label="Поиск по серверам" bind:value={query} spellcheck="false"/>
      {#if query}<button class="icon" aria-label="Очистить поиск" onclick={() => query = ''}><X size={15}/></button>{/if}
    </div>
    {#if $libraryError}
      <div class="error" role="alert">{$libraryError}<button onclick={() => refresh()}>Повторить</button></div>
    {/if}
    <div class="tree" role="group" bind:this={treeEl} ondragover={dragOver} ondrop={drop} ondragleave={dragLeave}>
      {#each groups as group (group.id)}
        {@const expanded = !!search || !collapsed.has(group.id)}
        <div class="group" data-folder={group.id} class:over={dropTarget === group.id}>
          {#if group.id}
            {@const label = folderEnvironment(group)}
            <div class="row folder" role="group" oncontextmenu={(e) => folderMenu(group, e)}>
              <button class="row-main" aria-expanded={expanded} onclick={() => { query = ''; toggle(group.id); }}>
                {#if expanded}<ChevronDown size={14}/>{:else}<ChevronRight size={14}/>{/if}
                <FolderIcon size={16}/><span class="truncate">{group.name}</span>
                {#if label}<EnvironmentBadge {label} />{/if}
                <small>{group.rows.length}</small>
              </button>
              <button class="icon pencil" title="Изменить папку" aria-label={'Изменить папку ' + group.name} onclick={() => edit(folderOf(group))}><Pencil size={14}/></button>
            </div>
          {/if}
          {#if expanded}
            <div class:nested={group.id > 0}>
              {#each group.rows as p (p.id)}
                {@const live = active.some(t => t.profileId === p.id && t.address === endpoint(p))}
                {@const label = serverLabel(p)}
                <div class="row host" role="group" class:chosen={selected?.profileId === p.id && selected.address === endpoint(p)}
                  draggable={view === 0} oncontextmenu={(e) => serverMenu(p, e)}
                  ondragstart={(e) => dragStart(e, p)} ondragend={finishDrag}>
                  <button class="row-main" title={'Подключиться: ' + endpoint(p)} onclick={() => connect(p)}>
                    <Server size={16}/>
                    <span class="host-label">
                      <span class="host-name"><span class="truncate">{p.name}</span>{#if label}<EnvironmentBadge {label} />{/if}</span>
                      <small class="truncate">{p.host}{p.port === 22 ? '' : ':' + p.port}</small>
                    </span>
                    {#if live}<i class="indicator connected"></i>{/if}
                  </button>
                  <button class="icon favorite" class:marked={p.favorite} title={p.favorite ? 'Убрать из избранного' : 'В избранное'}
                    aria-label={'Избранное: ' + p.name} aria-pressed={p.favorite} onclick={() => refresh({ action: 'toggleFavorite', id: p.id })}>
                    <Star size={14} fill={p.favorite ? 'currentColor' : 'none'}/>
                  </button>
                  <button class="icon pencil" aria-label={'Изменить сервер ' + p.name} title="Изменить сервер" onclick={() => edit(p)}><Pencil size={14}/></button>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      {:else}
        {#if !$libraryError}
          <div class="empty">
            {#if search}Серверы не найдены
            {:else if view === 1}Нажмите звезду у сервера, чтобы добавить его в избранное.
            {:else if view === 2}Здесь появятся серверы после успешного подключения из списка.
            {:else}
              <p>Нет сохранённых серверов</p>
              <button onclick={() => edit(blank())}><Plus size={16}/>Добавить сервер</button>
            {/if}
          </div>
        {/if}
      {/each}
      {#if dragId != null}
        <div class="rootdrop" class:over={dropTarget === 0}>
          <House size={16}/><span class="truncate">Без папки</span>
        </div>
      {/if}
    </div>
  {/if}
  <button class="sessions" onclick={() => show(3)}><i class="indicator" class:connected={active.length > 0}></i>
    Активные сеансы: {active.length}<ChevronRight size={14}/></button>
</aside>
<ContextMenu bind:this={menu} />

<style>
  .rootdrop {
    position: sticky;
    bottom: 0;
    background: var(--bg-panel);
    display: flex;
    align-items: center;
    gap: 8px;
    height: 34px;
    margin: 0 0 4px;
    padding: 0 9px;
    border-radius: 5px;
    color: var(--muted);
    font-size: 13px;
  }
  .rootdrop :global(svg) { color: var(--muted); }
  .rootdrop.over {
    background: var(--selected);
    color: var(--selected-fg);
    box-shadow: inset 0 0 0 1.5px var(--accent);
  }
  .rootdrop.over :global(svg) { color: var(--selected-fg); }
  .group.over { background: #4cddc017; border-radius: 6px; }
  .group.over > .row.folder {
    background: var(--selected);
    box-shadow: inset 0 0 0 1.5px var(--accent);
  }
  .group.over > .row.folder .row-main,
  .group.over > .row.folder .row-main :global(svg) { color: var(--selected-fg); }
</style>
