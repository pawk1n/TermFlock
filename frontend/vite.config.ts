import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// base './' — относительные пути для встраивания в desktop-окно Wails.

// Единственный источник номера версии — файл VERSION рядом с go.mod.
// Vite подставляет версию в __APP_VERSION__ при сборке.
// Тип этой константы объявлен в src/vite-env.d.ts.
const versionPath = fileURLToPath(new URL('../VERSION', import.meta.url));
const version = readFileSync(versionPath, 'utf8')
  .replace(/^\uFEFF/, '')
  .split(/\r?\n/)
  .map((line) => line.trim())
  .find(Boolean) ?? '';
if (!/^\d+\.\d+\.\d+(-[\w.]+)?$/.test(version)) {
  throw new Error(`Invalid version in ${versionPath}: ${JSON.stringify(version)} (expected MAJOR.MINOR.PATCH, for example 0.3.7)`);
}

export default defineConfig({
  base: './',
  define: {
    __APP_VERSION__: JSON.stringify(version)
  },
  plugins: [svelte()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2020'
  }
});
