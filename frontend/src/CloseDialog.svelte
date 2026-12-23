<script lang="ts">
  import type { Pane } from './workspace';

  export let panes: readonly Pane[];
  export let dismissed: () => void;
  let dialog: HTMLDialogElement;
  let ids: readonly number[] = [];
  type Action = 'close' | 'group' | 'disconnect' | 'reconnect';
  const actions = { close: 'Закрыть', group: 'Закрыть вкладку', disconnect: 'Отключиться', reconnect: 'Переподключиться' };
  let title = '';
  let action: Action = 'close';
  let accept: (() => void) | undefined;

  // Запоминаем только адресатов. Пока пользователь решает, SSH или передача
  // могут завершиться, поэтому состояния всегда берём из актуального списка.
  $: affected = ids.map(id => panes.find(p => p.id === id)).filter((p): p is Pane => !!p);
  $: transfers = affected.filter(p => p.transferring).length;
  $: active = affected.filter(p => p.status !== 'idle').length;

  export function ask(targets: readonly number[], operation: Action, onAccept: () => void, grouped = false) {
    if (dialog.open) return;
    ids = targets;
    action = operation;
    title = operation === 'close' ? (grouped ? 'Закрыть панель' : 'Закрыть вкладку') : actions[operation];
    accept = onAccept;
    dialog.showModal();
  }

  function finish(confirmed: boolean) {
    const perform = accept;
    accept = undefined;
    dialog.close();
    if (confirmed && affected.length === ids.length) perform?.();
    else dismissed();
    ids = [];
  }
</script>

<dialog bind:this={dialog} aria-labelledby="close-title" oncancel={e => { e.preventDefault(); finish(false); }}>
  <h2 id="close-title">{title}?</h2>
  {#if ids.length > 1}
    <p>Закроются все панели вкладки ({ids.length}). SSH-сеансов: {active}.</p>
    <ul>
      {#each affected as pane (pane.id)}
        <li>
          <code>{pane.status !== 'idle' || pane.lost ? pane.address : pane.title}</code>
          <span class:transfer={pane.transferring}>{pane.transferring ? 'Передача SFTP' :
            pane.status === 'active' ? 'Подключён' : pane.status === 'connecting' ? 'Подключение…' : 'Не подключён'}</span>
        </li>
      {/each}
    </ul>
  {:else}
    <code>{affected[0]?.address}</code>
    <p>{action === 'reconnect' ? 'Новое подключение откроется в этой же панели.' :
      active ? 'Прервётся соединение только в этой панели.' : 'Соединение уже завершено.'}</p>
  {/if}
  {#if transfers}
    <p class="error" role="alert">Незавершённые передачи SFTP: {transfers}. Они прервутся, и в папке назначения могут остаться неполные файлы.</p>
  {/if}
  <div class="actions">
    <button onclick={() => finish(false)}>Отмена</button>
    <button class={action === 'reconnect' ? 'primary' : 'danger'} disabled={affected.length !== ids.length}
      onclick={() => finish(true)}>{actions[action]}</button>
  </div>
</dialog>

<style>
  ul { margin: 12px 0; padding: 0; list-style: none; }
  li { display: flex; align-items: center; gap: 12px; padding: 8px 0; border-top: 1px solid var(--border); }
  li code { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  li span { font-size: 12px; color: var(--muted); }
  li span.transfer { color: var(--failure); }
</style>
