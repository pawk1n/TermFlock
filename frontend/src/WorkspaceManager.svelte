<script lang="ts">
  import { LayoutDashboard, Trash2 } from '@lucide/svelte';
  import { collection } from './collections';
  import type { Profile } from './library';
  import { captureLayout, type SavedLayout } from './savedLayouts';
  import type { Workspace } from './workspace';

  export let workspace: Workspace;
  export let profiles: readonly Profile[];
  export let restore: (layout: SavedLayout) => void;

  type Entry = { id: number; name: string; layout: SavedLayout };
  let dialog: HTMLDialogElement;
  let entries: Entry[] = [];
  let name = '', error = '', busy = false, loaded = false;
  let confirm: { action: 'save' | 'delete'; entry: Entry } | undefined;

  export function open() {
    if (dialog.open || busy) return;
    name = '';
    confirm = undefined;
    entries = [];
    loaded = false;
    dialog.showModal();
    void request('list');
  }

  async function request(action: 'list' | 'save' | 'delete', id = 0) {
    if (busy) return;
    busy = true;
    error = '';
    confirm = undefined;
    try {
      const result = await collection<Entry>('layouts', action === 'save'
        ? { action, id, name: name.trim(), layout: captureLayout(workspace, profiles) }
        : { action, id });
      entries = result.items;
      loaded = true;
      if (action === 'save') name = '';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Рабочие пространства недоступны.';
    } finally {
      busy = false;
    }
  }

  function save() {
    if (!name.trim() || !loaded || busy || confirm) return;
    const entry = entries.find(item => item.name === name.trim());
    if (entry) confirm = { action: 'save', entry };
    else void request('save');
  }

  function show(entry: Entry) {
    try {
      restore(entry.layout);
      dialog.close();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Не удалось открыть рабочее пространство.';
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="layouts-title"
  oncancel={e => { if (busy || confirm) e.preventDefault(); confirm = undefined; }}>
  <h2 id="layouts-title"><LayoutDashboard size={20}/>Рабочие пространства</h2>
  {#if confirm}
    <p>{confirm.action === 'save' ? 'Заменить текущей раскладкой' : 'Удалить'} «{confirm.entry.name}»?</p>
    <div class="actions">
      <button onclick={() => confirm = undefined}>Отмена</button>
      <button class="danger" onclick={() => { if (confirm) void request(confirm.action, confirm.entry.id); }}>
        {confirm.action === 'save' ? 'Заменить' : 'Удалить'}
      </button>
    </div>
  {:else}
    <form onsubmit={e => { e.preventDefault(); save(); }}>
      <label>Название рабочего пространства
        <input bind:value={name} maxlength="80" required placeholder="Например, Дежурство" autocomplete="off"/>
      </label>
      <button class="primary" disabled={busy || !loaded || !name.trim()}>Сохранить раскладку</button>
    </form>
    <p class="hint">Вкладок: {workspace.tabs.length} · Панелей: {workspace.panes.length}.
      Сохраняются только раскладка и ссылки на профили. Без сохранённого профиля откроется пустая форма.</p>
    <ul aria-label="Сохранённые пространства" aria-busy={busy}>
      {#each entries as entry (entry.id)}
        <li>
          <div><strong>{entry.name}</strong><br/><span class="hint">Вкладок: {entry.layout.tabs.length}</span></div>
          <button disabled={busy} onclick={() => show(entry)}>Открыть</button>
          <button class="icon" aria-label={'Удалить пространство ' + entry.name} disabled={busy}
            onclick={() => confirm = { action: 'delete', entry }}><Trash2 size={16}/></button>
        </li>
      {:else}
        {#if loaded}<li class="hint">Сохранённых пространств пока нет.</li>{/if}
      {/each}
    </ul>
    <p>Вкладки откроются рядом с текущими, <strong>без автоматического подключения</strong>.</p>
    {#if error}<div class="error" role="alert">{error}</div>{/if}
    <div class="actions">
      {#if !loaded && !busy}<button onclick={() => request('list')}>Повторить</button>{/if}
      <button disabled={busy} onclick={() => dialog.close()}>Закрыть</button>
    </div>
  {/if}
</dialog>

<style>
  dialog { width: min(600px, 94vw); }
  form, li { display: flex; align-items: end; gap: 10px; flex-wrap: wrap; }
  label { flex: 1 1 210px; }
  ul { padding: 0; list-style: none; max-height: 35vh; overflow: auto; }
  li { border-top: 1px solid var(--border); padding: 10px 3px; align-items: center; }
  li > div { min-width: 0; flex: 1; }
  li button { height: 30px; font-size: 13px; }
</style>
