<script lang="ts">
  import { onMount, tick } from 'svelte';
  import TerminalPane from './TerminalPane.svelte';
  import type { Tab, TabState } from './tabs';
  import { Copy, PanelLeft, Plus, RotateCw, X, Zap } from '@lucide/svelte';
  import Sidebar from './Sidebar.svelte';
  import QuickConnect from './QuickConnect.svelte';
  import LibraryEditor from './LibraryEditor.svelte';
  import ContextMenu from './ContextMenu.svelte';
  import { refresh, type Profile } from './library';

  let sequence = 0;
  let tabs: Tab[] = [];
  let current = 0;
  let pendingTab: Tab | null = null;
  type TabAction = 'close' | 'reconnect' | 'disconnect';
  let pendingAction: TabAction = 'close';
  const actionNames = {close: 'Закрыть вкладку', disconnect: 'Отключиться', reconnect: 'Переподключиться'};
  let tabMenuOpen = false;
  let confirm: HTMLDialogElement;
  let help: HTMLDialogElement;
  let editor: LibraryEditor;
  let sidebar: Sidebar;
  let quick: QuickConnect;
  let menu: ContextMenu;
  // Live panes by tab id; tabs are reordered in place, so a pane never remounts.
  const panes: Record<number, TerminalPane> = {};
  const narrow = window.matchMedia('(max-width:879px)');
  let visible = !narrow.matches;
  let limitDialog: HTMLDialogElement;
  const limit = 50;
  const DND = 'application/x-termflock-tab';
  let dragTab: number | null = null;
  let dropIndex: number | null = null;

  function select(id: number) {
    if (narrow.matches) visible = false;
    current = id;
    tick().then(() => {
      document.getElementById(`tab-${id}`)?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
      if (!document.querySelector('dialog[open]')) {
        document.querySelector<HTMLTextAreaElement>('.pane:not([hidden]) .term-host:not([hidden]) .xterm-helper-textarea')?.focus();
      }
    });
  }

  function add(initial?: Profile, fresh = false) {
    const reuse = !fresh && initial && tabs.find(t => t.id === current && t.empty);
    if (tabs.length >= limit && !reuse) return limitDialog.showModal();
    const id = ++sequence;
    const tab: Tab = { id, title: initial?.name || 'Новая сессия', initial,
      status: 'idle', pending: false, error: false, lost: false, transferring: false, empty: !initial, profileId: 0, address: '' };
    tabs = reuse ? tabs.map(t => t === reuse ? tab : t) : [...tabs, tab];
    select(id);
  }

  function update(id: number, state: TabState) {
    const tab = tabs.find(t => t.id === id);
    if (!tab || (Object.keys(state) as (keyof TabState)[]).every(k => tab[k] === state[k])) return;
    tabs = tabs.map(t => t === tab ? { ...tab, ...state } : t);
  }

  function remove(id: number) {
    delete panes[id];
    const index = tabs.findIndex(t => t.id === id);
    tabs = tabs.filter(t => t.id !== id);
    if (!tabs.length) add();
    else if (current === id) select(tabs[Math.min(index, tabs.length - 1)].id);
  }

  function close(tab: Tab, action: TabAction = 'close') {
    const latest = tabs.find(t => t.id === tab.id);
    if (!latest) return;
    if (action === 'reconnect' && !panes[latest.id]?.canReconnect()) return;
    if (latest.status === 'idle') return finishAction(latest.id, action);
    pendingTab = latest;
    pendingAction = action;
    confirm.showModal();
  }

  function finishAction(id: number, action: TabAction) {
    if (action === 'close') return remove(id);
    if (action === 'disconnect') return panes[id]?.disconnect();
    select(id);
    panes[id]?.reconnect();
  }

  function duplicate(id: number) {
    const copy = panes[id]?.duplicate();
    if (copy) add(copy, true);
  }

  function tabMenu(tab: Tab, e: MouseEvent) {
    menu.open(e, [
      { label: 'Новая вкладка', icon: Plus, hint: 'Ctrl Shift T', action: () => add() },
      { label: 'Дублировать', icon: Copy, hint: 'Ctrl Shift D', action: () => duplicate(tab.id) },
      { label: 'Переподключиться', icon: RotateCw, disabled: !panes[tab.id]?.canReconnect(),
        action: () => close(tab, 'reconnect') },
      { divider: true },
      { label: 'Закрыть вкладку', icon: X, hint: 'Ctrl Shift W', action: () => close(tab) },
    ]);
  }

  function tabDragStart(e: DragEvent, tab: Tab) {
    if (!e.dataTransfer) return;
    e.dataTransfer.setData(DND, String(tab.id));
    e.dataTransfer.effectAllowed = 'move';
    dragTab = tab.id;
  }

  function tabDragOver(e: DragEvent) {
    if (!e.dataTransfer) return;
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
    const index = tabs.findIndex(t => `tab-${t.id}` === tab.id);
    if (index < 0) { dropIndex = null; return; }
    const rect = tab.getBoundingClientRect();
    dropIndex = e.clientX < rect.left + rect.width / 2 ? index : index + 1;
  }

  function tabDrop(e: DragEvent) {
    if (!e.dataTransfer) return;
    if (dragTab == null || !e.dataTransfer.types.includes(DND)) {
      e.preventDefault();
      return;
    }
    e.preventDefault();
    const target = dropIndex;
    const from = tabs.findIndex(t => t.id === dragTab);
    endTabDrag();
    if (target == null || from < 0 || from === target || from === target - 1) return;
    const list = [...tabs];
    const [item] = list.splice(from, 1);
    list.splice(target > from ? target - 1 : target, 0, item);
    tabs = list;
    select(current);
  }

  function endTabDrag() {
    dragTab = null;
    dropIndex = null;
  }

  function shortcut(e: KeyboardEvent) {
    if (document.querySelector('dialog[open]') || !(e.ctrlKey || e.metaKey) || e.altKey) return;
    const index = tabs.findIndex(tab => tab.id === current);
    if (!e.shiftKey && e.code === 'KeyK') quick.open();
    else if (e.shiftKey && e.code === 'KeyT') { if (!e.repeat) add(); }
    else if (e.shiftKey && e.code === 'KeyD') { if (!e.repeat && tabs[index]) duplicate(tabs[index].id); }
    else if (e.shiftKey && e.code === 'KeyW') { if (!e.repeat) close(tabs[index]); }
    else if (e.code === 'PageUp' || e.code === 'PageDown') {
      const step = e.code === 'PageUp' ? -1 : 1;
      select(tabs[(index + step + tabs.length) % tabs.length].id);
    } else return;
    e.preventDefault();
    e.stopPropagation();
  }

  add();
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
  <button class="new" onclick={() => add()} disabled={tabs.length >= limit}><Plus size={16}/>Новая сессия</button>
</header>
<div class="workspace">
  <Sidebar bind:this={sidebar} bind:visible {tabs} {current} {select} connect={add}
    edit={(value, deleting) => editor.open(value, undefined, deleting)} help={() => help.showModal()}/>
  <div class="sessions-area">
  <div class="tabbar">
  <nav aria-label="Вкладки" ondragover={tabDragOver} ondrop={tabDrop}>
    {#each tabs as tab, index (tab.id)}
      <div class="tab" role="group" class:selected={current === tab.id} id={'tab-' + tab.id}
        class:insert-before={dropIndex === index} class:insert-after={dropIndex === index + 1}
        draggable="true" ondragstart={(e) => tabDragStart(e, tab)} ondragend={endTabDrag}
        oncontextmenu={(e) => tabMenu(tab, e)}>
        <button class="tab-title" aria-current={current === tab.id ? 'page' : undefined}
          title={tabMenuOpen ? undefined : tab.profileId || tab.status !== 'idle' ? tab.address : tab.title} onclick={() => select(tab.id)}>
          <span class="indicator" class:busy={tab.status === 'connecting'} class:connected={tab.status === 'active'}
            class:failed={tab.error} class:pending={tab.pending} class:lost={tab.lost}></span>
          <span class="truncate">{tab.title}</span>
        </button>
        <button class="icon" aria-label={'Закрыть: ' + tab.title} title={tabMenuOpen ? undefined : 'Закрыть вкладку (Ctrl+Shift+W)'} onclick={() => close(tab)}><X size={14}/></button>
      </div>
    {/each}
  </nav>
  <button class="icon add" aria-label="Новая вкладка" disabled={tabs.length >= limit}
    title={tabs.length >= limit ? 'Открыто 50 вкладок' : 'Новая вкладка (Ctrl+Shift+T)'} onclick={() => add()}><Plus size={18}/></button>
  </div>

{#each tabs as tab (tab.id)}
  <TerminalPane active={current === tab.id} initial={tab.initial}
    save={(p, done, draft) => editor.open(p, done, false, draft)}
    update={(state) => update(tab.id, state)}
    onClose={() => close(tab)}
    onInterrupt={() => close(tab, 'disconnect')}
    bind:this={panes[tab.id]} />
{/each}
  </div>
</div>
<LibraryEditor bind:this={editor} saved={id => sidebar.reveal(id)}/>
<QuickConnect bind:this={quick} connect={add}/>
<ContextMenu bind:this={menu} bind:visible={tabMenuOpen} />
<dialog bind:this={help} aria-label="Горячие клавиши">
  <h2>Горячие клавиши</h2>
  <p>Быстрое подключение <kbd>Ctrl K</kbd></p>
  <p>Новая вкладка <kbd>Ctrl Shift T</kbd></p>
  <p>Дублировать вкладку <kbd>Ctrl Shift D</kbd></p>
  <p>Закрыть вкладку <kbd>Ctrl Shift W</kbd></p>
  <p>Соседняя вкладка <kbd>Ctrl PageUp / PageDown</kbd></p>
  <div class="actions"><button onclick={() => help.close()}>Закрыть</button></div>
</dialog>
<dialog bind:this={limitDialog} aria-label="Лимит вкладок">
  <h2>Открыто 50 вкладок</h2><p>Закройте одну из них, чтобы открыть новую.</p>
  <div class="actions"><button onclick={() => limitDialog.close()}>Понятно</button></div>
</dialog>

<dialog bind:this={confirm} aria-labelledby="close-title" onclose={() => pendingTab = null}>
  <h2 id="close-title">{actionNames[pendingAction]}?</h2>
  <code>{pendingTab?.address}</code>
  <p>{pendingAction === 'reconnect' ? 'Текущий SSH-сеанс завершится. Новое подключение откроется в этой же вкладке.' : 'Соединение в этой вкладке будет прервано.'}</p>
  {#if pendingTab?.transferring}
    <p class="error">Передача SFTP прервётся. На сервере может остаться неполный файл.</p>
  {/if}
  <div class="actions">
    <button onclick={() => confirm.close()}>Отмена</button>
    <button class={pendingAction === 'reconnect' ? 'primary' : 'danger'} onclick={() => {
      confirm.close();
      if (pendingTab) finishAction(pendingTab.id, pendingAction);
    }}>{pendingAction === 'close' ? 'Закрыть' : actionNames[pendingAction]}</button>
  </div>
</dialog>

<style>
  .tab.insert-before { box-shadow: -2px 0 0 var(--accent); }
  .tab.insert-after { box-shadow: 2px 0 0 var(--accent); }
</style>
