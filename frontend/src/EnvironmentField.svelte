<script lang="ts">
  import EnvironmentBadge from './EnvironmentBadge.svelte';
  import {
    cleanEnvironmentColor, cleanEnvironmentName, customColor, environmentColorProblem, environmentLabel, environmentMode,
    environmentNameProblem, environmentPresets, isEnvironmentColor, switchEnvironment,
    type EnvironmentLabel, type EnvironmentMode
  } from './environment';

  // Поля сохраняемого профиля или папки (bind:). Меняются только выбором
  // режима и вводом своей метки; остальные поля объекта не затрагиваются.
  export let name: string | undefined;
  export let color: string | undefined;
  export let disabled: boolean | undefined = false;
  // У папки нет наследования: её пустые поля — «Без метки».
  export let isFolder = false;
  // Метка, которую профиль получит от своей папки: подсказка для «Из папки».
  export let inherited: EnvironmentLabel | undefined = undefined;

  // Режим выбирает select; пока открыта «Своя метка», поля объекта повторяют
  // черновик, даже если он совпал с пресетом. Компонент пересоздаётся при
  // каждом открытии редактора (key по поколению диалога).
  let mode: EnvironmentMode = environmentMode({ environment: name, environmentColor: color, environmentDisabled: disabled }, isFolder);
  // Черновик своей метки не теряется при переключении режимов; начинается
  // с текущих значений, чтобы от пресета можно было перейти к своей метке.
  let draft: EnvironmentLabel = { name: cleanEnvironmentName(name), color: cleanEnvironmentColor(color) || customColor };

  $: if (mode === 'custom') { name = draft.name; color = draft.color; disabled = false; }
  $: shown = environmentLabel({ environment: name, environmentColor: color });
  $: caption = mode === 'inherit' ? (inherited ? 'из папки' : 'нет метки')
    : mode === 'none' ? 'без метки' : shown ? '' : 'задайте имя и цвет';
  $: problem = mode === 'custom' ? environmentNameProblem(draft.name) || environmentColorProblem(draft.color) : '';
  $: picker = isEnvironmentColor(draft.color) ? draft.color : customColor;

  function choose(value: EnvironmentMode) {
    mode = value;
    const next = switchEnvironment(mode, draft);
    name = next.environment;
    color = next.environmentColor;
    disabled = next.environmentDisabled;
  }

  function pick(event: Event) {
    draft.color = (event.currentTarget as HTMLInputElement).value;
  }
</script>

<div class="env">
  <label>Окружение
    <span class="env-row">
      <select name="environment" value={mode} onchange={e => choose(e.currentTarget.value as EnvironmentMode)}>
        {#if !isFolder}<option value="inherit">Из папки</option>{/if}
        <option value="none">Без метки</option>
        {#each environmentPresets as preset (preset.name)}<option value={preset.name}>{preset.name}</option>{/each}
        <option value="custom">Своя метка</option>
      </select>
      {#if mode === 'inherit'}
        {#if inherited}<EnvironmentBadge label={inherited} />{/if}
      {:else if shown}
        <EnvironmentBadge label={shown} />
      {/if}
      {#if caption}<span class="caption">{caption}</span>{/if}
    </span>
  </label>
  <span class="presets">
    {#each environmentPresets as preset (preset.name)}
      <button type="button" aria-pressed={mode === preset.name} onclick={() => choose(preset.name)}>
        <EnvironmentBadge label={preset} />
      </button>
    {/each}
  </span>
  {#if mode === 'custom'}
    <div class="fields custom">
      <label>Имя метки
        <input name="environmentName" required maxlength="32" spellcheck="false" autocomplete="off" bind:value={draft.name}
          aria-invalid={!!environmentNameProblem(draft.name)} />
      </label>
      <div>
        <label for="environment-color">Цвет</label>
        <span class="color">
          <input type="color" aria-label="Палитра цветов" title="Выбрать цвет" value={picker} oninput={pick} />
          <input id="environment-color" name="environmentColor" required maxlength="7" placeholder="#RRGGBB" spellcheck="false" autocomplete="off"
            bind:value={draft.color} aria-invalid={!!environmentColorProblem(draft.color)} />
        </span>
      </div>
    </div>
    {#if problem}<p class="problem">{problem}</p>{/if}
  {/if}
</div>

<style>
  .env { margin-bottom: 16px; }
  .env-row { display: flex; align-items: center; gap: 10px; min-width: 0; }
  .env-row select { flex: 1; }
  .caption { color: var(--muted); font-size: 12px; white-space: nowrap; }
  .presets { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 6px; }
  .presets button { height: 25px; padding: 0 3px; border: 1px solid transparent; background: transparent; }
  .presets button:hover, .presets button[aria-pressed="true"] { border-color: var(--muted); }
  .custom { margin-top: 14px; margin-bottom: 0; }
  .color { display: flex; align-items: center; gap: 8px; }
  .color input[type='color'] { width: 44px; padding: 3px; flex: none; cursor: pointer; }
  .problem { margin: 8px 0 0; color: var(--error-fg); font-size: 12px; }
</style>
