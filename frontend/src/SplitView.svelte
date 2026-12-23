<script lang="ts">
  import { tick } from 'svelte';
  import SplitDivider from './SplitDivider.svelte';
  import { arrange, type Divider } from './splitLayout';
  import { neighbor } from './paneNavigation';
  import type { Pane, WorkspaceTab } from './workspace';

  export let tab: WorkspaceTab;
  export let panes: readonly Pane[];
  export let activate: (id: number) => void;
  export let resize: (divider: Divider, position?: number) => void;

  let width = 0, height = 0;
  let surface: HTMLDivElement;
  $: view = arrange(tab.layout, { width, height }, tab.maximized ? tab.focused : undefined);
  $: split = tab.layout.kind === 'split';

  export function adjacent(key: string) {
    // В развёрнутом режиме навигация использует сохранённую раскладку.
    const layout = tab.maximized ? arrange(tab.layout, { width, height }) : view;
    return neighbor(layout.panes, tab.focused, key);
  }

  // Перенос может изменить место панели, не меняя её ID и фокус.
  // При перетаскивании разделителя состав тот же: прокрутку не трогаем.
  $: composition = [...view.panes.keys()].join(',');
  $: focused = tab.focused;
  $: reveal(focused, composition);
  async function reveal(id: number, expected: string) {
    await tick();
    if (tab.focused !== id || composition !== expected) return;
    surface?.querySelector(`[data-pane="${id}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }

  function choose(id: number) {
    if (id !== tab.focused && view.panes.has(id)) activate(id);
  }

  function reset(id: symbol) {
    const divider = view.dividers.find(d => d.id === id);
    if (divider) resize(divider);
  }
</script>

<div class="split-viewport" bind:clientWidth={width} bind:clientHeight={height}>
  <div class="split-surface" bind:this={surface} style:width="{view.width}px" style:height="{view.height}px">
    <!-- Никогда не фильтруем по видимости: unmount закрывает SSH-поток. -->
    {#each panes as pane (pane.id)}
      {@const rect = view.panes.get(pane.id)}
      <div class="pane-slot" data-pane={pane.id} hidden={!rect}
        class:focused={split && tab.focused === pane.id}
        style:left="{rect?.x ?? 0}px" style:top="{rect?.y ?? 0}px"
        style:width="{rect?.width ?? 0}px" style:height="{rect?.height ?? 0}px"
        onpointerdowncapture={() => choose(pane.id)} onfocusin={() => choose(pane.id)}>
        <slot {pane} visible={!!rect} />
      </div>
    {/each}
    <!-- При смене состава панелей завершаем захват даже у границ с прежними размерами. -->
    {#key composition}
      {#each view.dividers as divider (divider.id)}
        <SplitDivider {divider} onMove={resize} onReset={reset} />
      {/each}
    {/key}
  </div>
</div>

<style>
  .split-viewport { flex: 1; min-width: 0; min-height: 0; overflow: auto; scrollbar-width: thin; }
  .split-surface { position: relative; }
  .pane-slot { position: absolute; container: pane / size; }
  .pane-slot.focused::after {
    content: ''; position: absolute; inset: 0; z-index: 2; pointer-events: none;
    box-shadow: inset 0 0 0 1px var(--accent);
  }
</style>
