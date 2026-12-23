<script lang="ts">
  import { labelColors, type EnvironmentLabel } from './environment';
  export let label: EnvironmentLabel;
  $: colors = labelColors(label.color);
</script>

<!-- Компактная метка: текст читаем на любом фоне, длинное имя обрезается
     и целиком видно в подсказке. Цвет — только у бейджа, не у окружения. -->
<span class="env-badge" style:background={colors.background} style:color={colors.foreground} title={label.name}>{label.name}</span>

<style>
  .env-badge {
    display: inline-block;
    flex: none;
    max-width: 96px;
    height: 17px;
    padding: 0 5px;
    border-radius: 4px;
    font: 600 11px/17px 'Segoe UI', system-ui, sans-serif;
    letter-spacing: .2px;
    text-align: center;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    user-select: none;
    vertical-align: middle;
  }
  /* В узкой панели пресеты остаются целиком, своё длинное имя обрезается. */
  @container pane (max-width: 480px) {
    .env-badge { max-width: 64px; }
  }
  @container pane (max-width: 380px) {
    .env-badge { max-width: 56px; }
  }
</style>
