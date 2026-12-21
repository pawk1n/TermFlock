<script lang="ts">
  import type { Prompt } from './stream';
  import { freshDraft, type Scope } from './library';
  import SecretField from './SecretField.svelte';
  export let question: Prompt;
  export let address: string;
  export let cancel: () => void;
  export let answer: (reply: object) => void;
  export let scope: Scope;
  export let createsProfile: boolean;
  let draft = { ...freshDraft(), scope };

  function submit(form: HTMLFormElement) {
    const data = new FormData(form);
    form.reset();
    switch (question.type) {
      case 'trust': answer({ trust: true }); break;
      case 'challenge': answer({ answers: data.getAll('response') }); break;
      default: answer({ [question.type]: data.get('secret'), scope: draft.scope });
    }
    draft = freshDraft();
  }
</script>

<div class="center prompt">
  <form autocomplete="off" onsubmit={(e) => { e.preventDefault(); submit(e.currentTarget); }}>
    <h2>{question.type === 'trust' ? 'Новый ключ сервера' : question.type === 'passphrase' ?
      'Разблокировка ключа' : question.type === 'challenge' ? 'Запрос SSH-сервера' : 'Вход по SSH'}</h2>
    <code>{address}</code>
    {#if question.type === 'trust'}
      <p>Сверьте отпечаток с администратором. Подтвердите, только если он совпадает.</p>
      <code>{question.algorithm}<br />{question.fingerprint}</code>
    {:else if question.type === 'challenge'}
      <div class="challenge">
        {#if question.name}<p>{question.name}</p>{/if}
        {#if question.instruction}<p>{question.instruction}</p>{/if}
        {#each question.questions ?? [] as text, i}
          <label>{text || `Ответ ${i + 1}`}<input type={question.echo?.[i] ? 'text' : 'password'}
            name="response" spellcheck="false" autocomplete="off" /></label>
        {/each}
      </div>
    {:else}
      <SecretField bind:draft phrase={question.type === 'passphrase'} required {createsProfile}/>
    {/if}
    <div class="actions">
      <button type="button" onclick={cancel}>Отмена</button>
      <button type="submit" class="primary">{question.type === 'trust' ? 'Доверять и сохранить' : 'Продолжить'}</button>
    </div>
  </form>
</div>
