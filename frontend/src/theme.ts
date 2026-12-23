import { writable } from 'svelte/store';
import type { ITheme } from '@xterm/xterm';

type Theme = 'dark' | 'light';
const key = 'termflock.theme';
function preference(): Theme {
  try { return localStorage.getItem(key) === 'light' ? 'light' : 'dark'; }
  catch { return 'dark'; }
}

export const theme = writable<Theme>(preference());
theme.subscribe(value => document.documentElement.dataset.theme = value);

export function toggleTheme() {
  theme.update(value => {
    const next = value === 'light' ? 'dark' : 'light';
    try { localStorage.setItem(key, next); }
    catch { /* В закрытом хранилище выбор действует до выхода. */ }
    return next;
  });
}

// Именованные цвета ANSI меняются вместе с фоном. Явные RGB задаёт сама оболочка.
export const terminalThemes: Record<Theme, ITheme> = {
  dark: {
    background: '#0b1015', foreground: '#d9e2e9', cursor: '#4cddc0',
    selectionBackground: 'rgba(45, 212, 191, 0.25)', cyan: '#2dd4bf', brightCyan: '#5eead4'
  },
  light: {
    background: '#ffffff', foreground: '#192f40', cursor: '#006859', cursorAccent: '#ffffff',
    selectionBackground: 'rgba(0, 133, 122, 0.24)',
    black: '#111922', red: '#a62232', green: '#1b682f', yellow: '#855309',
    blue: '#14499b', magenta: '#802075', cyan: '#006a63', white: '#455667',
    brightBlack: '#637080', brightRed: '#c52334', brightGreen: '#087944', brightYellow: '#945b00',
    brightBlue: '#005cc5', brightMagenta: '#9c309e', brightCyan: '#007571', brightWhite: '#26394d'
  }
};
