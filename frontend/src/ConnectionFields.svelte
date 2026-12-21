<script lang="ts">
  import { ChevronRight, FolderOpen } from '@lucide/svelte';
  import { freshDraft, type Draft, type Profile } from './library';
  import SecretField from './SecretField.svelte';
  import { pickKey } from './stream';

  export let profile: Profile;
  export let draft: Draft;
  export let editor = false;
  export let linked = false;
  let error = '';

  async function browse() {
    try {
      error = '';
      const path = await pickKey();
      if (path) profile.keyPath = path;
    } catch {
      error = 'Не удалось открыть выбор файла. Введите путь вручную.';
    }
  }
</script>

<div class="fields server">
  <label>Сервер<input name="host" required maxlength="253" placeholder="IP или имя хоста" spellcheck="false" bind:value={profile.host} /></label>
  <label>Порт<input name="port" required type="number" min="1" max="65535" bind:value={profile.port} /></label>
</div>
<div class="fields">
  <label>Пользователь<input name="user" required maxlength="64" placeholder="Логин" spellcheck="false" bind:value={profile.user} /></label>
  <label>Способ входа<select name="auth" bind:value={profile.auth} onchange={() => draft = freshDraft()}>
    <option value="password">Пароль</option>
    <option value="key">Файл SSH-ключа</option>
    <option value="agent">SSH Agent</option>
    <option value="interactive">Keyboard-interactive</option>
  </select></label>
</div>
{#if profile.auth === 'key'}
  <div class="fields server">
    <label>Закрытый ключ<input name="keyPath" required bind:value={profile.keyPath} spellcheck="false" placeholder="Путь к файлу" /></label>
    <button type="button" onclick={browse}><FolderOpen size={16}/>Обзор</button>
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
{/if}
{#if profile.auth === 'password' || profile.auth === 'key'}
  {#key profile.auth}
    <SecretField bind:draft {editor} saved={editor || linked ? profile.saved : ''} phrase={profile.auth === 'key'} createsProfile={!editor && !linked}/>
  {/key}
{/if}
{#if profile.auth !== 'interactive'}
  <details open={profile.mfa}>
    <summary><ChevronRight size={15}/>Дополнительные параметры</summary>
    <label class="check"><input type="checkbox" bind:checked={profile.mfa} /> Дополнительная проверка (MFA)</label>
  </details>
{/if}
