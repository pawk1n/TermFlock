<script lang="ts">
  import { Eye, EyeOff } from '@lucide/svelte';
  import type { Draft, Scope } from './library';
  const portable = import.meta.env.MODE === 'portable';
  export let draft: Draft;
  export let phrase: boolean;
  export let saved: Scope = '';
  export let editor = false;
  export let required = false;
  export let createsProfile = false;
  let visible = false;
  $: label = phrase ? 'Парольная фраза ключа' : 'Пароль';
  $: stored = saved === 'device' ? 'Сохранён в Windows' : 'В памяти до выхода';
</script>

<div class="secret-field">
  <label>{label}
    <span class="secret-input">
      <input name="secret" type={visible ? 'text' : 'password'} autocomplete="off" spellcheck="false"
        autocapitalize="none" {required} bind:value={draft.value}
        placeholder={saved && !draft.forget ? stored : required ? '' : 'Запросить при подключении'} />
      <button type="button" class="icon" aria-label={visible ? 'Скрыть' : 'Показать'} aria-pressed={visible} onclick={() => visible = !visible}>
        {#if visible}<EyeOff size={16}/>{:else}<Eye size={16}/>{/if}
      </button>
    </span>
  </label>
  <div class="remember">
    <label class="check"><input type="checkbox" checked={!!draft.scope}
      onchange={e => { draft.scope = e.currentTarget.checked ? (portable ? 'session' : 'device') : ''; draft.forget = false; }}/>
      {phrase ? 'Запомнить фразу' : 'Запомнить пароль'}</label>
    {#if draft.scope}
      <select aria-label="Срок хранения" bind:value={draft.scope}>
        {#if !portable}<option value="device">На этом устройстве</option>{/if}
        <option value="session">До выхода из TermFlock</option>
      </select>
    {:else if editor && saved}
      <button type="button" class="forget" onclick={() => draft.forget = !draft.forget}>
        {draft.forget ? 'Отменить удаление' : 'Забыть при сохранении'}
      </button>
    {/if}
  </div>
  {#if draft.scope && createsProfile}
    <small>После входа сервер появится в списке сохранённых.</small>
  {:else if editor && draft.value && !draft.scope}
    <small>Без галочки введённое значение не сохранится.</small>
  {:else if editor && draft.forget}
    <small>Сохранённый секрет будет удалён.</small>
  {/if}
</div>

<style>
  .secret-field { margin-bottom: 15px; }
  .secret-input { position: relative; }
  .secret-input input { padding-right: 40px; }
  .secret-input button { position: absolute; top: 6px; right: 6px; }
  .remember { display: flex; gap: 12px; align-items: center; margin-top: 10px; min-height: 30px; flex-wrap: wrap; }
  .remember .check { margin: 0; }
  .remember select { height: 30px; font-size: 13px; width: auto; }
  .forget { background: none; border: 0; color: var(--failure); font-size: 13px; height: 30px; }
  small { display: block; margin-top: 6px; color: var(--muted); }
</style>
