<script lang="ts">
  import { onMount } from 'svelte';
  import type { Divider } from './splitLayout';

  // Текущий снимок из arrange(); позиция — в координатах рабочей области.
  export let divider: Divider;
  // Снимок берётся в начале жеста и действителен, пока не изменилась внешняя геометрия.
  export let onMove: (snapshot: Divider, position: number) => void;
  export let onReset: (id: symbol) => void;

  const step = 10; // Шаг стрелок в пикселях, с Shift — в пять раз больше.
  let el: HTMLDivElement;
  let dragging = false;
  // Активный жест: grab — смещение указателя от линии при захвате,
  // base — клиентская координата начала рабочей области.
  let gesture: {
    pointerId: number; snapshot: Divider; grab: number; base: number; last: number;
    moved: boolean; previous: Element | null;
  } | null = null;

  // Свои сдвиги меняют только позицию вдоль оси. origin, span, min, max и
  // поперечная геометрия зависят от размеров области и соседних границ.
  function same(a: Divider, b: Divider) {
    return a.id === b.id && a.origin === b.origin && a.span === b.span && a.min === b.min && a.max === b.max
      && (a.direction === 'right' ? a.y === b.y && a.height === b.height : a.x === b.x && a.width === b.width);
  }

  function down(e: PointerEvent) {
    if (e.button !== 0 || !e.isPrimary || gesture) return;
    const along = divider.direction === 'right';
    const rect = el.getBoundingClientRect();
    const line = along ? rect.left : rect.top;
    const at = along ? divider.x : divider.y;
    gesture = { pointerId: e.pointerId, snapshot: divider, base: line - at,
      grab: (along ? e.clientX : e.clientY) - line, last: at, moved: false, previous: document.activeElement };
    dragging = true;
    // Захват направляет события границе, а курсор определяет элемент под указателем.
    document.documentElement.classList.add(along ? 'divider-drag-col' : 'divider-drag-row');
    try { el.setPointerCapture(e.pointerId); } catch { end(); }
  }

  function move(e: PointerEvent) {
    if (!gesture || e.pointerId !== gesture.pointerId) return;
    const along = divider.direction === 'right';
    const rect = el.getBoundingClientRect();
    // Рабочая область сдвинулась или прокрутилась: снимок больше не соответствует экрану.
    if (Math.abs((along ? rect.left : rect.top) - (along ? divider.x : divider.y) - gesture.base) > 0.5) return end();
    // Линия сохраняет смещение хвата: указатель остаётся там же относительно неё.
    const position = Math.round((along ? e.clientX : e.clientY) - gesture.base - gesture.grab);
    if (position === gesture.last) return;
    gesture.last = position;
    gesture.moved = true;
    onMove(gesture.snapshot, position);
  }

  function end() {
    if (!gesture) return;
    const { pointerId, moved, previous } = gesture;
    gesture = null;
    dragging = false;
    document.documentElement.classList.remove('divider-drag-col', 'divider-drag-row');
    if (el.hasPointerCapture(pointerId)) el.releasePointerCapture(pointerId);
    // После перетаскивания фокус возвращается туда, где был (обычно терминал);
    // щелчок без сдвига оставляет его на границе — для стрелок.
    if (moved && previous instanceof HTMLElement && previous.isConnected && document.activeElement === el) {
      previous.focus();
    }
  }

  // Внешняя геометрия изменилась: снимок жеста недействителен.
  $: if (gesture && !same(divider, gesture.snapshot)) end();

  function key(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const along = divider.direction === 'right';
    const sign = e.key === (along ? 'ArrowRight' : 'ArrowDown') ? 1
      : e.key === (along ? 'ArrowLeft' : 'ArrowUp') ? -1 : 0;
    if (e.key === 'Enter') { if (!e.repeat) onReset(divider.id); }
    else if (sign) onMove(divider, divider[along ? 'x' : 'y'] + sign * step * (e.shiftKey ? 5 : 1));
    else return;
    // Обработанные клавиши не должны дойти до терминала и прокрутить область.
    e.preventDefault();
    e.stopPropagation();
  }

  // Окно потеряло фокус или разделитель размонтирован — жест завершён.
  onMount(() => {
    const cancel = () => end();
    window.addEventListener('blur', cancel);
    return () => { window.removeEventListener('blur', cancel); end(); };
  });
</script>

<!-- Сфокусируемый separator — виджет (APG «Window Splitter»): tabindex и
     обработчики обязательны, хотя Svelte считает роль неинтерактивной. -->
<!-- svelte-ignore a11y_no_noninteractive_tabindex a11y_no_noninteractive_element_interactions -->
<div bind:this={el} class="divider" class:dragging class:fixed={divider.min === divider.max}
  class:right={divider.direction === 'right'} class:down={divider.direction === 'down'}
  role="separator" tabindex="0" aria-label="Граница панелей"
  aria-orientation={divider.direction === 'right' ? 'vertical' : 'horizontal'}
  aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(divider.ratio * 100)}
  style="left: {divider.x}px; top: {divider.y}px; width: {divider.width}px; height: {divider.height}px"
  onpointerdown={down} onpointermove={move} onpointerup={end} onpointercancel={end} onlostpointercapture={end}
  ondblclick={() => onReset(divider.id)} onkeydown={key}></div>

<style>
  /* Выше контента панелей и их рамки фокуса (2), ниже модальных слоёв приложения. */
  .divider {
    position: absolute;
    z-index: 3;
    background: var(--edge);
    touch-action: none;
    user-select: none;
    transition: background-color .12s;
  }
  /* Область захвата 9 px вокруг линии не меняет её геометрию. */
  .divider::before { content: ''; position: absolute; }
  .right { cursor: col-resize; }
  .down { cursor: row-resize; }
  .right::before { top: 0; bottom: 0; left: -4px; right: -4px; }
  .down::before { left: 0; right: 0; top: -4px; bottom: -4px; }
  .divider:not(.fixed):hover, .divider.dragging { background: var(--accent); }
  .divider.fixed { cursor: default; }
  .divider:focus-visible { outline: 2px solid var(--accent); outline-offset: 3px; }

  :global(html.divider-drag-col) { cursor: col-resize; }
  :global(html.divider-drag-row) { cursor: row-resize; }
  :global(html.divider-drag-col *), :global(html.divider-drag-row *) { cursor: inherit !important; }
</style>
