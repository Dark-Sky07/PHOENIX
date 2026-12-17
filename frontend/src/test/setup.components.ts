import { afterEach, vi } from 'vitest';
import { cleanup } from '@testing-library/react';
import { createElement, type CSSProperties } from 'react';
import i18next from 'i18next';
import { initReactI18next } from 'react-i18next';

import enUS from '../../../internal/web/translation/en-US.json';

vi.mock('persian-calendar-suite', () => ({
  PersianDateTimePicker: () => null,
}));

type TestResponsiveContainerProps = {
  className?: string;
  id?: string;
  style?: CSSProperties;
};

// jsdom intentionally has no layout engine. Recharts starts every responsive
// chart at an invalid -1 by -1 size before ResizeObserver can report a browser
// measurement, so its development warning is unrelated to the production
// layout. Component tests cover our chart wrapper and data transformation, not
// Recharts internals, so replace only its responsive renderer with a stable
// placeholder rather than hiding console output or changing production code.
function TestResponsiveContainer({ className, id, style }: TestResponsiveContainerProps) {
  return createElement('div', { className, id, style, 'data-testid': 'recharts-responsive-container' });
}

vi.mock('recharts', async () => {
  const actual = await vi.importActual<typeof import('recharts')>('recharts');
  return { ...actual, ResponsiveContainer: TestResponsiveContainer };
});

if (typeof globalThis.localStorage === 'undefined') {
  const store = new Map<string, string>();
  const storage = {
    getItem: (k: string) => (store.has(k) ? store.get(k)! : null),
    setItem: (k: string, v: string) => { store.set(k, String(v)); },
    removeItem: (k: string) => { store.delete(k); },
    clear: () => { store.clear(); },
    key: (i: number) => Array.from(store.keys())[i] ?? null,
    get length() { return store.size; },
  } as Storage;
  Object.defineProperty(globalThis, 'localStorage', { value: storage, configurable: true });
  Object.defineProperty(globalThis, 'sessionStorage', { value: storage, configurable: true });
}

if (!window.matchMedia) {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
}

if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = () => {};
}

// jsdom deliberately omits pseudo-element styles, while Ant Design asks for
// them when measuring controls. The base computed style is sufficient for DOM
// tests and avoids jsdom's noisy "Not implemented" virtual-console warning.
const nativeGetComputedStyle = window.getComputedStyle.bind(window);
const zeroLengthProperties = new Set([
  'padding-top', 'padding-bottom', 'border-top-width', 'border-bottom-width',
]);
const getComputedStyleWithoutPseudo = ((element: Element) => {
  const style = nativeGetComputedStyle(element);
  const getPropertyValue = style.getPropertyValue.bind(style);
  // rc-input's textarea autosizer sums these values. Browsers return `0px`
  // for unset lengths; jsdom returns an empty string, which would become NaN.
  return new Proxy(style, {
    get(target, property) {
      if (property === 'getPropertyValue') {
        return (name: string) => {
          const value = getPropertyValue(name);
          // jsdom exposes the CSS keyword `medium` for unset borders; browsers
          // resolve it to pixels before rc-input measures it.
          if (zeroLengthProperties.has(name) && !Number.isFinite(Number.parseFloat(value))) return '0px';
          return value;
        };
      }
      const value = Reflect.get(target, property, target);
      return typeof value === 'function' ? value.bind(target) : value;
    },
  });
}) as typeof window.getComputedStyle;
window.getComputedStyle = getComputedStyleWithoutPseudo;
Object.defineProperty(globalThis, 'getComputedStyle', { configurable: true, value: getComputedStyleWithoutPseudo });

// CodeMirror reads range geometry for its selection layer. Browsers provide
// these APIs; jsdom does not. Empty geometry accurately models its zero-layout
// environment and keeps the test output focused on application failures.
if (!Range.prototype.getClientRects) {
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
}
if (!Range.prototype.getBoundingClientRect) {
  Range.prototype.getBoundingClientRect = () => new DOMRect();
}

if (!i18next.isInitialized) {
  void i18next.use(initReactI18next).init({
    lng: 'en-US',
    fallbackLng: 'en-US',
    resources: { 'en-US': { translation: enUS } },
    interpolation: { escapeValue: false, prefix: '{', suffix: '}' },
    returnNull: false,
  });
}

afterEach(async () => {
  cleanup();
  document.body.innerHTML = '';
  /*
   * React 19 defers passive-effect flushes onto a macrotask (setImmediate),
   * whose callback reads `window.event`. If one is still queued when vitest
   * tears down the jsdom environment, it fires after `window` is gone and
   * throws "window is not defined". Drain a few macrotask ticks here so any
   * pending callback runs while `window` still exists. Several ticks are used
   * because a microtask resolving mid-drain (rc-trigger/AntD) can queue a new
   * one behind the first.
   */
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
});

import { HttpUtil } from '@/utils';

vi.mock('axios', () => {
  return {
    default: {
      get: vi.fn().mockResolvedValue({ data: { success: true, obj: {} } }),
      post: vi.fn().mockResolvedValue({ data: { success: true, obj: {} } }),
    }
  };
});

// eslint-disable-next-line @typescript-eslint/no-explicit-any
vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: {} } as any);
// eslint-disable-next-line @typescript-eslint/no-explicit-any
vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: {} } as any);
