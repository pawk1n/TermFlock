<script lang="ts">
  import { onMount, tick } from 'svelte';
  import TerminalPane from './TerminalPane.svelte';
  import SplitView from './SplitView.svelte';
  import CloseDialog from './CloseDialog.svelte';
  import {
    activeTab, closePane, closeTab, createWorkspace, movePane, moveTab, openTab, paneLimit, resizeSplit, selectPane,
    splitActive, toggleMaximize, updatePane, type PaneState, type WorkspaceTab
  } from './workspace';
  import { maxPanes, paneIds, type Direction, type Divider } from './splitLayout';
  import { ArrowRightLeft, Copy, Maximize2, Minimize2, PanelLeft, Plus, RotateCw, SquareArrowOutUpRight,
    SquareSplitHorizontal, SquareSplitVertical, X, Zap } from '@lucide/svelte';
  import Sidebar from './Sidebar.svelte';
  import QuickConnect from './QuickConnect.svelte';
  import LibraryEditor from './LibraryEditor.svelte';
  import ContextMenu, { type MenuItem } from './ContextMenu.svelte';
  import { library, refresh, type Profile } from './library';
  import { paneLabels, type EnvironmentLabel } from './environment';
  import EnvironmentBadge from './EnvironmentBadge.svelte';
  import CommandManager from './CommandManager.svelte';
  import WorkspaceManager from './WorkspaceManager.svelte';
  import { restoreLayout, type SavedLayout } from './savedLayouts';

  let workspace = createWorkspace();
  $: current = activeTab(workspace);
  $: byId = new Map(workspace.panes.map(p => [p.id, p]));
  // Метки окружения панелей — из текущей библиотеки, а не из копии профиля
  // в панели: правка метки меняет бейджи без переподключения. Профиль,
  // перепривязанный к другому адресу, метки панели не даёт.
  let labels: ReadonlyMap<number, EnvironmentLabel | undefined>;
  $: labels = paneLabels(workspace.panes, $library);
  $: split = current.layout.kind === 'split';
  // Список в боковой панели следует порядку вкладок, а не порядку создания SSH-сеансов.
  $: sessions = workspace.tabs.flatMap(t => paneIds(t.layout).map(id => byId.get(id)!));
  $: atLimit = workspace.panes.length >= paneLimit;
  $: splitLimit = atLimit ? `Открыто ${paneLimit} панелей` :
    paneIds(current.layout).length >= maxPanes ? `Во вкладке уже ${maxPanes} панели` : '';
  type PaneAction = 'close' | 'reconnect' | 'disconnect';
  let tabMenuOpen = false;
  let confirm: CloseDialog;
  let moveDialog: HTMLDialogElement;
  let moving: number | null = null;
  let destination: number | null = null;
  let help: HTMLDialogElement;
  let editor: LibraryEditor;
  let sidebar: Sidebar;
  let quick: QuickConnect;
  let commands: CommandManager;
  let layouts: WorkspaceManager;
  let commandTarget: number | undefined;
  let menu: ContextMenu;
  let view: SplitView;
  const terminals = new Map<number, TerminalPane>();
  const narrow = window.matchMedia('(max-width:879px)');
  let visible = !narrow.matches;
  let limitDialog: HTMLDialogElement;
  const DND = 'application/x-termflock-tab';
  const PANE_DND = 'application/x-termflock-pane';
  let dragTab: number | null = null;
  let dragPane: number | null = null;
  let receiveTab: number | null = null;
  let dropIndex: number | null = null;

  function bindTerminal(id: number, terminal: TerminalPane | null) {
    if (terminal) terminals.set(id, terminal);
    else terminals.delete(id);
  }

  async function revealCurrent(refocus = false) {
    if (narrow.matches) visible = false;
    await tick();
    document.getElementById(`tab-${current.id}`)?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
    // При смене панели TerminalPane сам передаёт фокус после обновления DOM.
    if (refocus) terminals.get(current.focused)?.focus();
  }

  function select(id: number) {
    if (!byId.has(id)) return;
    const next = selectPane(workspace, id);
    const refocus = next === workspace;
    if (next !== workspace) workspace = next;
    void revealCurrent(refocus);
  }

  function add(initial?: Profile, fresh = false) {
    const next = openTab(workspace, initial, fresh);
    if (next === workspace) return limitDialog.showModal();
    workspace = next;
    void revealCurrent();
  }

  function openCommands() {
    commandTarget = current.focused;
    commands.open();
  }

  function previewCommand(text: string) {
    return commandTarget === current.focused && terminals.get(current.focused)?.previewCommand(text) === true;
  }

  function restore(layout: SavedLayout) {
    workspace = restoreLayout(workspace, layout, $library.profiles);
    void revealCurrent(true);
  }

  function divide(direction: Direction, id = current.focused, profile?: Profile) {
    if (!byId.has(id)) return;
    const target = selectPane(workspace, id);
    const next = splitActive(target, direction, profile);
    if (next === target) return;
    workspace = next;
    void revealCurrent();
  }

  function maximize(id: number) {
    const tab = workspace.tabs.find(t => paneIds(t.layout).includes(id));
    if (!tab) return;
    workspace = toggleMaximize(selectPane(workspace, tab.focused), id);
    void revealCurrent(true);
  }

  function resize(divider: Divider, position?: number) {
    const next = resizeSplit(workspace, divider, position);
    if (next !== workspace) workspace = next;
  }

  function activate(id: number) {
    // Событие внутри панели: не переводим фокус с поля ввода или кнопки в xterm.
    const next = selectPane(workspace, id);
    if (next !== workspace) workspace = next;
  }

  function update(id: number, state: PaneState) {
    const next = updatePane(workspace, id, state);
    if (next !== workspace) workspace = next;
  }

  function close(id: number, action: PaneAction = 'close') {
    const pane = byId.get(id);
    if (!pane || (action === 'reconnect' && !terminals.get(id)?.canReconnect())) return;
    if (pane.status === 'idle' && !pane.transferring) return finishAction(id, action);
    const grouped = workspace.tabs.some(t => t.layout.kind === 'split' && paneIds(t.layout).includes(id));
    confirm.ask([id], action, () => finishAction(id, action), grouped);
  }

  function requestCloseTab(tabId: number) {
    const tab = workspace.tabs.find(t => t.id === tabId);
    if (!tab) return;
    if (tab.layout.kind === 'pane') return close(tab.focused);
    const ids = paneIds(tab.layout);
    confirm.ask(ids, 'group', () => {
      const target = workspace.tabs.find(t => t.id === tabId);
      if (!target || target.layout !== tab.layout) return;
      workspace = closeTab(workspace, tabId);
      void revealCurrent(true);
    });
  }

  function finishAction(id: number, action: PaneAction) {
    if (!byId.has(id)) return;
    if (action === 'close') {
      workspace = closePane(workspace, id);
      void revealCurrent(true);
      return;
    }
    if (action === 'disconnect') return terminals.get(id)?.disconnect();
    select(id);
    terminals.get(id)?.reconnect();
  }

  function duplicate(id: number) {
    const copy = terminals.get(id)?.duplicate();
    if (copy) add(copy, true);
  }

  function transfer(id: number, to: number | null, direction: Direction = 'right') {
    const next = movePane(workspace, id, to, direction);
    if (next === workspace) return;
    workspace = next;
    void revealCurrent(true);
  }

  function canReceive(tab: WorkspaceTab, id: number) {
    const ids = paneIds(tab.layout);
    return !ids.includes(id) && ids.length < maxPanes;
  }

  async function chooseDestination(id: number) {
    const target = workspace.tabs.find(t => canReceive(t, id));
    if (!target || !byId.has(id)) return;
    moving = id;
    destination = target.id;
    await tick();
    moveDialog.showModal();
  }

  function finishMove(direction?: Direction) {
    moveDialog.close();
    if (direction && moving !== null && destination !== null) transfer(moving, destination, direction);
    else void revealCurrent(true);
    moving = destination = null;
  }

  function paneMenu(id: number, e: MouseEvent) {
    const tab = workspace.tabs.find(t => paneIds(t.layout).includes(id));
    if (!tab) return;
    const grouped = tab.layout.kind === 'split';
    const disabled = atLimit || paneIds(tab.layout).length >= maxPanes;
    const items: MenuItem[] = [
      { label: 'Новая вкладка', icon: Plus, disabled: atLimit, hint: 'Ctrl Shift T', action: () => add() },
      { label: 'Дублировать', icon: Copy, disabled: atLimit, hint: 'Ctrl Shift D', action: () => duplicate(id) },
      { label: 'Переподключиться', icon: RotateCw, disabled: !terminals.get(id)?.canReconnect(),
        action: () => close(id, 'reconnect') },
      { divider: true },
      { label: 'Разделить вправо', icon: SquareSplitHorizontal, hint: 'Ctrl Shift E', disabled, action: () => divide('right', id) },
      { label: 'Разделить вниз', icon: SquareSplitVertical, hint: 'Ctrl Shift O', disabled, action: () => divide('down', id) }
    ];
    const restore = tab.maximized && tab.focused === id;
    if (grouped) items.push({
      label: restore ? 'Восстановить раскладку' : 'Развернуть панель',
      icon: restore ? Minimize2 : Maximize2, hint: 'Ctrl Shift Enter', action: () => maximize(id)
    });
    if (grouped) items.push({ label: 'В отдельную вкладку', icon: SquareArrowOutUpRight, action: () => transfer(id, null) });
    if (workspace.tabs.length > 1) items.push({
      label: 'Перенести в другую вкладку…', icon: ArrowRightLeft,
      disabled: !workspace.tabs.some(t => canReceive(t, id)), action: () => chooseDestination(id)
    });
    items.push({ divider: true },
      { label: grouped ? 'Закрыть панель' : 'Закрыть вкладку', icon: X, hint: 'Ctrl Shift W', action: () => close(id) });
    if (grouped) items.push({ label: 'Закрыть вкладку', danger: true, icon: X, action: () => requestCloseTab(tab.id) });
    menu.open(e, items);
  }

  function tabDragStart(e: DragEvent, tab: WorkspaceTab) {
    if (!e.dataTransfer) return;
    e.dataTransfer.setData(DND, String(tab.id));
    e.dataTransfer.effectAllowed = 'move';
    dragTab = tab.id;
  }

  function paneDragStart(e: DragEvent, id: number) {
    if (!e.dataTransfer) return;
    e.dataTransfer.setData(PANE_DND, String(id));
    e.dataTransfer.effectAllowed = 'move';
    dragPane = id;
  }

  function paneTarget(e: DragEvent) {
    const id = dragPane;
    if (id === null || !e.dataTransfer?.types.includes(PANE_DND)) return;
    const el = e.target instanceof Element ? e.target.closest('.tab') : null;
    return workspace.tabs.find(t => `tab-${t.id}` === el?.id && canReceive(t, id));
  }

  function tabDragOver(e: DragEvent) {
    if (!e.dataTransfer) return;
    if (dragPane !== null) {
      e.preventDefault();
      receiveTab = paneTarget(e)?.id ?? null;
      e.dataTransfer.dropEffect = receiveTab === null ? 'none' : 'move';
      return;
    }
    if (dragTab == null || !e.dataTransfer.types.includes(DND)) {
      // Refuse foreign drags instead of letting WebView2 navigate on drop.
      e.preventDefault();
      e.dataTransfer.dropEffect = 'none';
      dropIndex = null;
      return;
    }
    const tab = e.target instanceof Element ? e.target.closest<HTMLElement>('.tab') : null;
    if (!tab) { dropIndex = null; return; }
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    const index = workspace.tabs.findIndex(t => `tab-${t.id}` === tab.id);
    if (index < 0) { dropIndex = null; return; }
    const rect = tab.getBoundingClientRect();
    dropIndex = e.clientX < rect.left + rect.width / 2 ? index : index + 1;
  }

  function tabDrop(e: DragEvent) {
    if (!e.dataTransfer) return;
    if (dragPane !== null) {
      e.preventDefault();
      const id = dragPane, target = paneTarget(e);
      endTabDrag();
      if (target && e.dataTransfer.getData(PANE_DND) === String(id)) transfer(id, target.id);
      return;
    }
    if (dragTab == null || !e.dataTransfer.types.includes(DND)) {
      e.preventDefault();
      return;
    }
    e.preventDefault();
    const target = dropIndex;
    const id = dragTab;
    endTabDrag();
    if (target == null) return;
    const next = moveTab(workspace, id, target);
    if (next === workspace) return;
    workspace = next;
    void revealCurrent(true);
  }

  function endTabDrag() {
    dragTab = null;
    dragPane = receiveTab = null;
    dropIndex = null;
  }

  function shortcut(e: KeyboardEvent) {
    if (e.defaultPrevented || e.isComposing || document.querySelector('dialog[open], [role="menu"]')) return;
    if (e.altKey) {
      if (!split || e.shiftKey || e.metaKey || e.ctrlKey || !e.key.startsWith('Arrow')) return;
      if (e.target instanceof Element && e.target.closest('aside, header, select, .sftp, .prompt')) return;
      const id = view.adjacent(e.key);
      if (id !== undefined) select(id);
    } else if (!e.ctrlKey && !e.metaKey) return;
    else if (e.shiftKey && (e.code === 'KeyE' || e.code === 'KeyO')) {
      if (!e.repeat) divide(e.code === 'KeyE' ? 'right' : 'down');
    } else if (split && e.shiftKey && e.code === 'Enter') {
      if (!e.repeat) maximize(current.focused);
    } else if (!e.shiftKey && e.code === 'KeyK') quick.open();
    else if (e.shiftKey && e.code === 'KeyT') { if (!e.repeat) add(); }
    else if (e.shiftKey && e.code === 'KeyD') { if (!e.repeat) duplicate(current.focused); }
    else if (e.shiftKey && e.code === 'KeyW') { if (!e.repeat) close(current.focused); }
    else if (e.code === 'PageUp' || e.code === 'PageDown') {
      const { tabs } = workspace;
      const index = tabs.findIndex(tab => tab.id === current.id);
      const step = e.code === 'PageUp' ? -1 : 1;
      select(tabs[(index + step + tabs.length) % tabs.length].focused);
    } else return;
    e.preventDefault();
    e.stopPropagation();
  }

  onMount(() => {
    refresh();
    const collapse = () => { if (narrow.matches) visible = false; };
    narrow.addEventListener('change', collapse);
    window.addEventListener('keydown', shortcut, true);
    return () => {
      narrow.removeEventListener('change', collapse);
      window.removeEventListener('keydown', shortcut, true);
    };
  });
</script>

<header>
  <div class="brand">
    <svg width="29" height="25" viewBox="0 0 34 28" fill="currentColor" aria-hidden="true">
      <path d="M0 3l13 5 5-6 7 1-10 12-8-4Z"/><path d="M2 15l10 4 10-10h7L14 25l-7-3Z" opacity=".76"/><path d="M20 22h13v3H18Z"/>
    </svg>TermFlock
  </div>
  <button class="icon" title="Боковая панель" aria-label="Боковая панель" aria-expanded={visible} onclick={() => visible = !visible}><PanelLeft size={17}/></button>
  <button class="quick" onclick={() => quick.open()}><Zap size={16}/>Быстрое подключение<kbd>Ctrl K</kbd></button>
  <button class="new" onclick={() => add()} disabled={atLimit}><Plus size={16}/>Новая сессия</button>
</header>
<div class="workspace">
  <Sidebar bind:this={sidebar} bind:visible {sessions} {labels} current={current.focused} {select} connect={add}
    {paneMenu} {openCommands} openLayouts={() => layouts.open()} refocus={() => terminals.get(current.focused)?.focus()}
    canSplit={!splitLimit} split={(p, direction) => divide(direction, current.focused, p)}
    edit={(value, deleting) => editor.open(value, undefined, deleting)} help={() => help.showModal()}/>
  <div class="sessions-area">
  <div class="tabbar">
  <nav aria-label="Вкладки" ondragover={tabDragOver} ondrop={tabDrop}
    ondragleave={e => { if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) receiveTab = null; }}>
    {#each workspace.tabs as tab, index (tab.id)}
      {@const pane = byId.get(tab.focused)!}
      {@const label = labels.get(pane.id)}
      {@const ids = paneIds(tab.layout)}
      {@const count = ids.length}
      {@const transferring = ids.some(id => byId.get(id)?.transferring)}
      <div class="tab" role="group" class:selected={current.id === tab.id} id={'tab-' + tab.id}
        class:receiving={receiveTab === tab.id}
        class:insert-before={dropIndex === index} class:insert-after={dropIndex === index + 1}
        draggable="true" ondragstart={(e) => tabDragStart(e, tab)} ondragend={endTabDrag}
        oncontextmenu={(e) => paneMenu(pane.id, e)}>
        <button class="tab-title" aria-current={current.id === tab.id ? 'page' : undefined}
          title={tabMenuOpen ? undefined : (label ? label.name + ' · ' : '') +
            (pane.profileId || pane.status !== 'idle' ? pane.address : pane.title)} onclick={() => select(pane.id)}>
          <span class="indicator" class:busy={pane.status === 'connecting'} class:connected={pane.status === 'active'}
            class:failed={pane.error} class:pending={pane.pending} class:lost={pane.lost}></span>
          {#if label}<EnvironmentBadge {label} />{/if}
          <span class="truncate">{pane.title}</span>
          {#if count > 1}<small class="pane-count" title="Панелей во вкладке">{count}</small>{/if}
          {#if transferring}<ArrowRightLeft size={14} aria-label="Передача SFTP" color="var(--accent)" />{/if}
        </button>
        <button class="icon" aria-label={count > 1 ? `Закрыть вкладку: ${count} панели` : 'Закрыть: ' + pane.title}
          title={tabMenuOpen ? undefined : count > 1 ? 'Закрыть всю вкладку' : 'Закрыть вкладку (Ctrl+Shift+W)'}
          onclick={() => requestCloseTab(tab.id)}><X size={14}/></button>
      </div>
    {/each}
  </nav>
  <button class="icon add" aria-label="Новая вкладка" disabled={atLimit}
    title={atLimit ? `Открыто ${paneLimit} панелей` : 'Новая вкладка (Ctrl+Shift+T)'} onclick={() => add()}><Plus size={18}/></button>
  <div class="split-actions">
    <button class="icon" aria-label="Разделить вправо" title={splitLimit || 'Разделить вправо (Ctrl+Shift+E)'}
      disabled={!!splitLimit} onclick={() => divide('right')}><SquareSplitHorizontal size={17}/></button>
    <button class="icon" aria-label="Разделить вниз" title={splitLimit || 'Разделить вниз (Ctrl+Shift+O)'}
      disabled={!!splitLimit} onclick={() => divide('down')}><SquareSplitVertical size={17}/></button>
  </div>
  </div>

<SplitView bind:this={view} tab={current} panes={workspace.panes} {activate} {resize} let:pane let:visible={shown}>
  <TerminalPane visible={shown} focused={current.focused === pane.id} initial={pane.initial} manual={pane.manual ?? false} label={labels.get(pane.id)}
    grouped={split && shown} maximized={!!current.maximized} onMaximize={() => maximize(pane.id)}
    onMenu={e => paneMenu(pane.id, e)}
    draggable={workspace.tabs.length > 1} onDrag={e => paneDragStart(e, pane.id)} onDragEnd={endTabDrag}
    save={(p, done, draft) => editor.open(p, done, false, draft)}
    update={(state) => update(pane.id, state)}
    onClose={() => close(pane.id)}
    onInterrupt={() => close(pane.id, 'disconnect')}
    bind:this={() => terminals.get(pane.id), terminal => bindTerminal(pane.id, terminal)} />
</SplitView>
  </div>
</div>
<LibraryEditor bind:this={editor} saved={id => sidebar.reveal(id)}/>
<QuickConnect bind:this={quick} connect={add}/>
<CommandManager bind:this={commands} preview={previewCommand}
  canInsert={current.focused === commandTarget && byId.get(current.focused)?.status === 'active'}/>
<WorkspaceManager bind:this={layouts} {workspace} profiles={$library.profiles} {restore}/>
<ContextMenu bind:this={menu} bind:visible={tabMenuOpen} />
<dialog bind:this={help} aria-label="Горячие клавиши">
  <h2>Горячие клавиши</h2>
  <p>Быстрое подключение <kbd>Ctrl K</kbd></p>
  <p>Вставить из буфера <kbd>Shift Insert</kbd></p>
  <p>Новая вкладка <kbd>Ctrl Shift T</kbd></p>
  <p>Дублировать сеанс <kbd>Ctrl Shift D</kbd></p>
  <p>Разделить вправо / вниз <kbd>Ctrl Shift E / O</kbd></p>
  <p>Соседняя панель <kbd>Alt ← ↑ → ↓</kbd></p>
  <p>Развернуть / восстановить <kbd>Ctrl Shift Enter</kbd></p>
  <p>Закрыть панель <kbd>Ctrl Shift W</kbd></p>
  <p>Соседняя вкладка <kbd>Ctrl PageUp / PageDown</kbd></p>
  <div class="actions"><button onclick={() => help.close()}>Закрыть</button></div>
</dialog>
<dialog bind:this={limitDialog} aria-label="Лимит панелей">
  <h2>Открыто {paneLimit} панелей</h2><p>Закройте одну из них, чтобы открыть новую.</p>
  <div class="actions"><button onclick={() => limitDialog.close()}>Понятно</button></div>
</dialog>

<CloseDialog bind:this={confirm} panes={workspace.panes} dismissed={() => void revealCurrent(true)} />
<dialog bind:this={moveDialog} aria-labelledby="move-title" oncancel={e => { e.preventDefault(); finishMove(); }}>
  <h2 id="move-title">Перенести панель</h2>
  {#if moving !== null}
    <code>{byId.get(moving)?.title}</code>
    <label>Вкладка назначения
      <select bind:value={destination}>
        {#each workspace.tabs as tab, i (tab.id)}
          {@const ids = paneIds(tab.layout)}
          {#if !ids.includes(moving)}
            <option value={tab.id} disabled={ids.length >= maxPanes}>
              {i+1}. {byId.get(tab.focused)?.title} ({ids.length}/{maxPanes})
            </option>
          {/if}
        {/each}
      </select>
    </label>
  {/if}
  <p>Панель откроется рядом с выбранной панелью этой вкладки. Соединение и передача файлов сохранятся.</p>
  <div class="actions">
    <button onclick={() => finishMove()}>Отмена</button>
    <button onclick={() => finishMove('down')}><SquareSplitVertical size={15}/>Вниз</button>
    <button class="primary" onclick={() => finishMove('right')}><SquareSplitHorizontal size={15}/>Вправо</button>
  </div>
</dialog>

<style>
  dialog label { margin-top: 16px; }
  dialog select { min-width: 0; width: 100%; }
  .split-actions { display: flex; margin-left: auto; padding-left: 8px; gap: 4px; border-left: 1px solid var(--border); }
  .split-actions button { width: 30px; height: 28px; }
  .pane-count { padding: 1px 5px; border-radius: 4px; background: var(--control); color: var(--secondary); }
  .selected .pane-count { background: var(--selected); color: var(--accent); }
  .tab.insert-before { box-shadow: -2px 0 0 var(--accent); }
  .tab.insert-after { box-shadow: 2px 0 0 var(--accent); }
  .tab.receiving { background: var(--selected); box-shadow: inset 0 0 0 1px var(--accent); }
  /* Метка во вкладке компактнее: заголовок вкладки не шире 215 px. */
  button.tab-title :global(.env-badge) { max-width: 72px; }
</style>
