<script module lang="ts">
  import type { LucideIcon } from '@lucide/svelte';

  export type MenuChild = { label: string; icon?: LucideIcon; disabled?: boolean; action: () => void };
  export type MenuEntry = {
    label: string; icon?: LucideIcon; hint?: string; danger?: boolean;
    disabled?: boolean; children?: MenuChild[]; action?: () => void;
  };
  export type MenuItem = { divider: true } | MenuEntry;
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import { ChevronRight } from '@lucide/svelte';

  let menuEl: HTMLDivElement;
  let subEl: HTMLDivElement;
  export let visible = false;
  let previous: HTMLElement | null = null;
  let x = 0, y = 0;
  let items: MenuItem[] = [];
  let sub: { entries: MenuChild[]; x: number; y: number } | null = null;

  export function open(at: MouseEvent, entries: MenuItem[]) {
    at.preventDefault();
    previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    items = entries;
    const anchor = at.type === 'click' && at.currentTarget instanceof Element
      ? at.currentTarget.getBoundingClientRect() : null;
    x = anchor?.left ?? at.clientX;
    y = anchor?.bottom ?? at.clientY;
    sub = null;
    visible = true;
    // The cursor point is not a safe anchor: a small or zoomed WebView2 window
    // can put a menu opened near an edge outside the viewport.
    void tick().then(() => {
      if (!visible || !menuEl) return;
      menuEl.focus({ preventScroll: true });
      const rect = menuEl.getBoundingClientRect();
      x = Math.min(x, Math.max(6, window.innerWidth - rect.width - 8));
      y = Math.min(y, Math.max(6, window.innerHeight - rect.height - 8));
    });
  }

  export function close() {
    visible = false;
    sub = null;
  }

  function pick(item: MenuEntry | MenuChild) {
    if (item.disabled) return;
    close();
    item.action?.();
  }

  function expand(item: MenuEntry, row: HTMLElement) {
    if (item.disabled || !item.children?.length) { sub = null; return; }
    const edge = menuEl.getBoundingClientRect();
    sub = { entries: item.children, x: edge.right + 1, y: row.getBoundingClientRect().top };
    void tick().then(() => {
      if (!visible || !sub || !subEl) return;
      const width = subEl.offsetWidth, height = subEl.offsetHeight;
      let left = sub.x;
      if (left + width > window.innerWidth - 6) left = Math.max(6, edge.left - width - 1);
      sub = { ...sub, x: left, y: Math.min(sub.y, Math.max(6, window.innerHeight - height - 6)) };
    });
  }

  function key(e: KeyboardEvent) {
    if (!visible || e.isComposing) return;
    if (e.key === 'Escape' || e.key === 'Tab') {
      close();
      previous?.focus({ preventScroll: true });
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const root = subEl?.contains(document.activeElement) ? subEl : menuEl;
      const rows = [...root.querySelectorAll<HTMLButtonElement>('button:enabled')];
      if (!rows.length) return;
      const index = rows.findIndex(row => row === document.activeElement);
      if (root === menuEl) sub = null;
      const next = e.key === 'ArrowDown' ? index + 1 : index <= 0 ? rows.length - 1 : index - 1;
      rows[next % rows.length]?.focus();
    } else if (e.key === 'ArrowRight' && menuEl.contains(document.activeElement)) {
      const row = document.activeElement;
      if (!(row instanceof HTMLButtonElement) || !row.hasAttribute('aria-haspopup')) return;
      row.click();
      void tick().then(() => subEl?.querySelector<HTMLButtonElement>('button:enabled')?.focus());
    } else if (e.key === 'ArrowLeft' && sub) {
      menuEl.querySelector<HTMLButtonElement>('[aria-expanded="true"]')?.focus();
      sub = null;
    } else return;
    e.preventDefault();
    e.stopPropagation();
  }

  function press(e: PointerEvent) {
    if (!visible) return;
    const target = e.target;
    if (target instanceof Node && (menuEl?.contains(target) || subEl?.contains(target))) return;
    close();
  }
</script>

<svelte:window onkeydown={key} onpointerdown={press} onblur={close} />
{#if visible}
  <div class="menu" role="menu" tabindex="-1" bind:this={menuEl} style={`left:${x}px; top:${y}px;`}
    oncontextmenu={(e) => e.preventDefault()}>
    {#each items as item}
      {#if 'divider' in item}
        <hr class="sep" />
      {:else}
        <button type="button" role="menuitem" class:danger={item.danger} disabled={item.disabled}
          aria-haspopup={item.children ? 'menu' : undefined}
          aria-expanded={item.children ? sub?.entries === item.children : undefined}
          onpointerenter={(e) => expand(item, e.currentTarget)}
          onclick={(e) => { if (item.children) expand(item, e.currentTarget); else pick(item); }}>
          {#if item.icon}<svelte:component this={item.icon} size={15} />{/if}
          <span class="label">{item.label}</span>
          {#if item.children}
            <span class="more"><ChevronRight size={14} /></span>
          {:else if item.hint}
            <kbd>{item.hint}</kbd>
          {/if}
        </button>
      {/if}
    {/each}
  </div>
  {#if sub}
    <div class="menu" role="menu" tabindex="-1" bind:this={subEl} style={`left:${sub.x}px; top:${sub.y}px;`}
      oncontextmenu={(e) => e.preventDefault()}>
      {#each sub.entries as item}
        <button type="button" role="menuitem" disabled={item.disabled} onclick={() => pick(item)}>
          {#if item.icon}<svelte:component this={item.icon} size={15} />{/if}
          <span class="label">{item.label}</span>
        </button>
      {/each}
    </div>
  {/if}
{/if}

<style>
  .menu {
    position: fixed;
    z-index: 40;
    min-width: 196px;
    max-width: min(340px, calc(100vw - 16px));
    max-height: calc(100vh - 16px);
    overflow-y: auto;
    outline: none;
    padding: 5px;
    display: flex;
    flex-direction: column;
    gap: 1px;
    background: var(--surface);
    border: 1px solid var(--edge);
    border-radius: 8px;
    box-shadow: 0 3px 10px #0002, 0 12px 32px #0003;
    user-select: none;
  }
  .menu button {
    display: flex;
    align-items: center;
    gap: 9px;
    width: 100%;
    height: 31px;
    min-width: 0;
    padding: 0 9px;
    border: none;
    border-radius: 5px;
    background: transparent;
    color: var(--secondary);
    font: 13px 'Segoe UI', system-ui, sans-serif;
    justify-content: start;
    text-align: left;
    flex-shrink: 0;
    cursor: pointer;
  }
  .menu button:disabled { opacity: .45; cursor: default; }
  .menu button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .menu button:not(:disabled):hover { background: var(--hover); color: var(--strong); }
  .menu .label { flex: 1; min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .menu button :global(svg) { color: var(--muted); }
  .menu kbd { margin-left: auto; }
  .menu .more { display: flex; margin-left: auto; color: var(--muted); }
  .menu hr.sep { border: none; height: 1px; margin: 4px 3px; background: var(--border); }
  .menu button.danger, .menu button.danger :global(svg) { color: var(--failure); }
  .menu button.danger:not(:disabled):hover { background: var(--error-bg); color: var(--error-fg); }
</style>
