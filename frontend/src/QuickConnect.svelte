<script lang="ts">
  import { ArrowRight, Server, Zap } from '@lucide/svelte';
  import { endpoint, library, matches, quickProfile, type Profile } from './library';
  import { profileEnvironment } from './environment';
  import EnvironmentBadge from './EnvironmentBadge.svelte';

  export let connect: (p: Profile) => void;
  let dialog: HTMLDialogElement;
  let text = '';
  $: results = $library.profiles.filter(p => matches(p, text)).sort((a,b) => b.lastUsed - a.lastUsed).slice(0,6);
  $: direct = quickProfile(text);
  $: exactAddress = !!direct && (text.includes('@') || text.includes(':'));
  $: first = exactAddress ? direct : results[0] ?? direct;

  export function open() {
    text = '';
    dialog.showModal();
    dialog.querySelector('input')?.focus();
  }

  function choose(p: Profile) {
    dialog.close();
    connect(p);
  }
</script>

<dialog class="quick-dialog" bind:this={dialog} aria-label="Быстрое подключение">
  <form autocomplete="off" onsubmit={e => { e.preventDefault(); if (first) choose(first); }}>
    <div class="search"><Zap size={17}/><input aria-label="Адрес или название" placeholder="Сервер или user@host:порт" bind:value={text} spellcheck="false"/>
      <button type="button" class="icon" onclick={() => dialog.close()}>Esc</button>
    </div>
    {#if !exactAddress}
      {#each results as p}
        {@const label = profileEnvironment(p, $library.folders)}
        <button type="button" class="quick-result" onclick={() => choose(p)}><Server size={16}/><span class="truncate">{p.name}</span>
          {#if label}<EnvironmentBadge {label} />{/if}<small class="truncate">{endpoint(p)}</small><ArrowRight size={15}/></button>
      {/each}
    {/if}
    {#if direct}
      <button class="quick-result" type="button" onclick={() => direct && choose(direct)}><Zap size={16}/>{direct.user ? 'Подключиться' : 'Заполнить адрес'}<small class="truncate">{text}</small><ArrowRight size={15}/></button>
    {:else if !results.length}
      <p class="hint">{text ? 'Проверьте адрес и порт. Для IPv6 используйте [адрес]:порт.' : 'Введите имя пользователя и адрес, например ops@web-01:22.'}</p>
    {/if}
    <button hidden type="submit">Выбрать</button>
  </form>
</dialog>
