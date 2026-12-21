<script lang="ts">
  import { tick } from 'svelte';
  import { FolderPlus, Server, Star, Trash2 } from '@lucide/svelte';
  import { apply, blank, errorText, freshDraft, library, normalize, type Draft, type Folder, type Profile } from './library';
  import ConnectionFields from './ConnectionFields.svelte';

  let dialog: HTMLDialogElement;
  let profile = blank();
  let draft = freshDraft();
  let generation = 0;
  let folder: Folder = { id: 0, name: '' };
  let isFolder = false, deleting = false, busy = false, error = '';
  let onSave: ((p: Profile) => void) | undefined;
  export let saved: (folderId: number) => void;
  $: item = isFolder ? folder : profile;
  $: title = isFolder ? (folder.id ? 'Изменить папку' : 'Новая папка')
    : (profile.id ? 'Изменить сервер' : 'Сохранить сервер');

  export async function open(value: Profile | Folder, callback?: (p: Profile) => void, remove = false, secret?: Draft) {
    if (dialog.open) return;
    onSave = callback;
    generation++;
    draft = secret ? { ...secret } : freshDraft();
    if ('host' in value) {
      profile = { ...value, name: value.name || value.host };
      isFolder = false;
    } else {
      folder = { ...value };
      isFolder = true;
    }
    error = '';
    deleting = remove;
    await tick();
    dialog.showModal();
    dialog.querySelector('input')?.select();
  }

  async function submit() {
    if (busy) return;
    busy = true;
    error = '';
    try {
      if (deleting) {
        await apply({ action: isFolder ? 'deleteFolder' : 'deleteProfile', id: item.id });
      } else if (isFolder) {
        await apply({ action: 'saveFolder', folder: { ...folder, name: folder.name.trim() } });
      } else {
        if (draft.scope && !draft.value) throw new Error('Введите значение, которое нужно запомнить.');
        const stored = await apply({ action: 'saveProfile', profile: normalize(profile),
          draft: draft.scope || draft.forget ? { ...draft } : undefined });
        if (stored) onSave?.(stored);
      }
      if (!deleting) saved(isFolder ? folder.id : profile.folderId);
      dialog.close();
    } catch (e) {
      error = errorText(e);
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="editor-heading" onclose={() => { onSave = undefined; draft = freshDraft(); }} oncancel={e => { if (busy) e.preventDefault(); }}>
  <form autocomplete="off" onsubmit={e => { e.preventDefault(); submit(); }}>
    {#if deleting}
      <h2 id="editor-heading">{isFolder ? 'Удалить папку?' : 'Удалить сервер?'}</h2>
      <p>«{item.name}» · {isFolder ? 'Серверы останутся в списке без папки.' : 'Открытые сеансы продолжат работу.'}</p>
    {:else}
      <h2 id="editor-heading">{#if isFolder}<FolderPlus/>{:else}<Server/>{/if}{title}</h2>
      {#if isFolder}
        <label>Название папки<input name="name" maxlength="80" required bind:value={folder.name} /></label>
      {:else}
        <div class="fields">
          <label>Название<input name="name" required maxlength="80" placeholder="Например, web-01" bind:value={profile.name} /></label>
          <label>Папка<select name="folder" bind:value={profile.folderId}>
            <option value={0}>Без папки</option>
            {#each $library.folders as f}<option value={f.id}>{f.name}</option>{/each}
          </select></label>
        </div>
        {#key generation}<ConnectionFields bind:profile bind:draft editor />{/key}
        <label class="check"><input type="checkbox" bind:checked={profile.favorite}/><Star size={15}/>В избранное</label>
        <p class="hint">Коды MFA и содержимое ключей не сохраняются. Смена адреса, логина или способа входа сбросит привязку пароля.</p>
      {/if}
    {/if}
    {#if error}<div class="error" role="alert">{error}</div>{/if}
    <div class="actions">
      {#if item.id && !deleting}
        <button type="button" class="icon remove" title="Удалить" aria-label="Удалить" disabled={busy}
          onclick={() => { deleting = true; error = ''; }}><Trash2 size={17}/></button>
      {/if}
      <button type="button" disabled={busy} onclick={() => dialog.close()}>Отмена</button>
      <button type="submit" disabled={busy || (!deleting && !item.name.trim())} class={deleting ? 'danger' : 'primary'}>
        {deleting ? 'Удалить' : 'Сохранить'}
      </button>
    </div>
  </form>
</dialog>
