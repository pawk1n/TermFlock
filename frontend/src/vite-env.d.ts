/// <reference types="svelte" />
/// <reference types="vite/client" />

// Глобальная константа, которую Vite подставляет через define из файла
// VERSION рядом с go.mod (см. vite.config.ts). Объявлена здесь, чтобы
// svelte-check знал её тип без дополнительных пакетов.
declare const __APP_VERSION__: string;
