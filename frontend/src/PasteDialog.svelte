<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { ClipboardPaste } from '@lucide/svelte';
  import EnvironmentBadge from './EnvironmentBadge.svelte';
  import type { EnvironmentLabel } from './environment';
  import { cleanPaste, inspectPaste } from './safePaste';

  export let address: string;
  export let label: EnvironmentLabel | undefined;
  export let initial: string;
  export let bracketed: boolean;
  export let finish: (text?: string) => void;

  let dialog: HTMLDialogElement;
  let text = initial.replace(/\r\n?/g, '\n');
  $: check = inspectPaste(text, bracketed);
  onMount(() => {
    dialog.showModal();
    dialog.querySelector('button')?.focus();
    return () => dialog?.close();
  });

  function close(value?: string) {
    dialog.close();
    text = '';
    finish(value);
  }

  async function edit(value: string) {
    text = value;
    await tick();
    dialog.querySelector('textarea')?.focus();
  }
</script>

<dialog bind:this={dialog} aria-label="Проверка вставки" oncancel={e => { e.preventDefault(); close(); }}>
  <h2><ClipboardPaste size={20}/>Проверка вставки</h2>
  <div class="target">{#if label}<EnvironmentBadge {label}/>{/if}<code>{address}</code></div>
  {#if check.multiline}
    <p class="attention">Переводы строк могут запустить команды сразу.
      {#if check.trailing}В конце текста есть перевод строки.{/if}</p>
  {/if}
  {#if check.tab}<p class="attention">Табуляция может вызвать автодополнение в оболочке.</p>{/if}
  <label>Текст для вставки
    <textarea bind:value={text} spellcheck="false" autocomplete="off" autocapitalize="off" rows="7"></textarea>
  </label>
  {#if check.tooLarge}<div class="error" role="alert">Превышен лимит ввода 1 МиБ.</div>{/if}
  {#if check.blocked}
    <div class="error" role="alert">Скрытый или управляющий символ {check.blocked}. Удалите такие символы перед вставкой.</div>
  {/if}
  <div class="actions">
    <button onclick={() => close()}>Отмена</button>
    {#if check.blocked}<button onclick={() => edit(cleanPaste(text))}>Удалить скрытые символы</button>{/if}
    {#if check.trailing}<button onclick={() => edit(text.replace(/\n+$/, ''))}>Убрать переносы в конце</button>{/if}
    <button class="primary" disabled={!check.allowed} onclick={() => close(text)}>Вставить</button>
  </div>
</dialog>

<style>
  dialog { width: min(630px, 94vw); }
  .target { display: flex; gap: 8px; align-items: center; margin-bottom: 14px; }
  code { min-width: 0; }
  .attention { color: var(--warning); font-size: 13px; }
  textarea { font: 14px/1.5 Consolas, monospace; tab-size: 4; resize: vertical; max-height: 40vh;
    padding: 10px; border-radius: 5px; background: var(--field); color: var(--fg); border: 1px solid var(--edge); }
  textarea:focus { outline: 2px solid var(--accent); }
  .actions { flex-wrap: wrap; }
</style>
