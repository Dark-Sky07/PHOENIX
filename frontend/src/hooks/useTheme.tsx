import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { theme as antdTheme } from 'antd';
import type { ThemeConfig } from 'antd';

const STORAGE_DARK = 'dark-mode';
const STORAGE_ULTRA = 'isUltraDarkThemeEnabled';
const BRAND_ACCENTS: Record<string, string> = { ocean: '#1677FF', forest: '#1C9A68', sunset: '#D9485F' };

function validBrandTheme(value: string): string {
  return ['default', ...Object.keys(BRAND_ACCENTS)].includes(value) ? value : 'default';
}

function validBrandColor(value: string): string {
  return /^#[0-9a-fA-F]{6}$/.test(value) ? value.toUpperCase() : '';
}

function rgba(hex: string, alpha: number): string {
  const color = validBrandColor(hex);
  if (!color) return `rgba(232, 80, 2, ${alpha})`;
  const r = Number.parseInt(color.slice(1, 3), 16);
  const g = Number.parseInt(color.slice(3, 5), 16);
  const b = Number.parseInt(color.slice(5, 7), 16);
  return `rgba(${r}, ${g}, ${b}, ${alpha})`;
}

function readBool(key: string, fallback: boolean): boolean {
  const raw = localStorage.getItem(key);
  if (raw === null) return fallback;
  return raw === 'true';
}

export type ThemeMode = 'light' | 'dark' | 'ultra';

function applyDom(isDark: boolean, isUltra: boolean) {
  const effectiveUltra = isDark && isUltra;
  document.body.classList.toggle('dark', isDark);
  document.body.classList.toggle('light', !isDark);
  if (effectiveUltra) {
    document.documentElement.setAttribute('data-theme', 'ultra-dark');
  } else {
    document.documentElement.removeAttribute('data-theme');
  }
  const msg = document.getElementById('message');
  if (msg) {
    msg.classList.toggle('dark', isDark);
    msg.classList.toggle('light', !isDark);
  }
}

// module load so the document is in the right theme before React mounts.
const initialDark = readBool(STORAGE_DARK, true);
const initialUltra = initialDark && readBool(STORAGE_ULTRA, false);
const initialMode: ThemeMode = !initialDark ? 'light' : initialUltra ? 'ultra' : 'dark';
applyDom(initialDark, initialUltra);

// ---------------------------------------------------------------------------
// PHOENIX "Solar Flame & Obsidian Ash" (ققنوس) theme — antd token layer.
// The CSS side of the same palette lives in styles/theme.css; keep the two in
// sync when touching colours. Fonts are self-hosted (see main.tsx) and reach
// antd through the CSS variables declared there.
// ---------------------------------------------------------------------------

const FONT_SANS = 'var(--font-sans)';
const FONT_MONO = 'var(--font-mono)';

const SHARED_TOKENS = {
  fontFamily: FONT_SANS,
  fontFamilyCode: FONT_MONO,
  fontSize: 14,
  fontSizeHeading1: 34,
  fontSizeHeading2: 26,
  fontSizeHeading3: 21,
  fontSizeHeading4: 17,
  fontSizeHeading5: 15,
  lineHeight: 1.55,
  borderRadius: 12,
  borderRadiusLG: 16,
  borderRadiusSM: 9,
  borderRadiusXS: 7,
  controlHeight: 36,
  controlHeightLG: 44,
  controlHeightSM: 28,
  controlOutlineWidth: 3,
  motionDurationMid: '0.18s',
  motionDurationSlow: '0.26s',
  wireframe: false,
};

const LIGHT_TOKENS = {
  ...SHARED_TOKENS,
  colorPrimary: '#d9480f',
  colorInfo: '#d97706',
  colorSuccess: '#16a34a',
  colorWarning: '#d97706',
  colorError: '#dc2626',
  colorLink: '#b83708',
  colorBgBase: '#f6f1e9',
  colorBgLayout: 'transparent',
  colorBgContainer: 'rgba(255, 255, 255, 0.88)',
  colorBgElevated: '#ffffff',
  colorBgSpotlight: '#1c1612',
  colorBorder: '#e3dbd0',
  colorBorderSecondary: '#ede6dc',
  colorText: '#1c1612',
  colorTextSecondary: 'rgba(28, 22, 18, 0.72)',
  colorTextTertiary: 'rgba(28, 22, 18, 0.52)',
  colorTextQuaternary: 'rgba(28, 22, 18, 0.32)',
  colorFill: 'rgba(217, 72, 15, 0.08)',
  colorFillSecondary: 'rgba(217, 72, 15, 0.055)',
  colorFillTertiary: 'rgba(41, 31, 22, 0.04)',
  colorFillQuaternary: 'rgba(41, 31, 22, 0.025)',
  controlOutline: 'rgba(217, 72, 15, 0.22)',
  boxShadow: '0 1px 2px rgba(41, 31, 22, 0.05), 0 12px 32px -20px rgba(120, 62, 24, 0.16)',
  boxShadowSecondary: '0 4px 12px rgba(41, 31, 22, 0.08), 0 22px 44px -22px rgba(180, 72, 15, 0.22)',
};

const DARK_TOKENS = {
  ...SHARED_TOKENS,
  colorPrimary: '#e85002',
  colorInfo: '#f59e0b',
  colorSuccess: '#34d399',
  colorWarning: '#fbbf24',
  colorError: '#fb7185',
  colorLink: '#fb923c',
  colorBgBase: '#14151b',
  colorBgLayout: 'transparent',
  colorBgContainer: 'rgba(28, 31, 41, 0.82)',
  colorBgElevated: '#202430',
  colorBgSpotlight: '#2b2f3f',
  colorBorder: '#2b2f3f',
  colorBorderSecondary: '#232735',
  colorText: '#f3f4f7',
  colorTextSecondary: 'rgba(243, 244, 247, 0.74)',
  colorTextTertiary: 'rgba(243, 244, 247, 0.5)',
  colorTextQuaternary: 'rgba(243, 244, 247, 0.3)',
  colorFill: 'rgba(232, 80, 2, 0.14)',
  colorFillSecondary: 'rgba(255, 255, 255, 0.065)',
  colorFillTertiary: 'rgba(255, 255, 255, 0.045)',
  colorFillQuaternary: 'rgba(255, 255, 255, 0.025)',
  controlOutline: 'rgba(232, 80, 2, 0.32)',
  boxShadow: '0 1px 2px rgba(0, 0, 0, 0.35), 0 18px 40px -24px rgba(0, 0, 0, 0.65)',
  boxShadowSecondary: '0 6px 16px rgba(0, 0, 0, 0.42), 0 26px 52px -24px rgba(232, 80, 2, 0.2)',
};

const ULTRA_DARK_TOKENS = {
  ...DARK_TOKENS,
  colorPrimary: '#ff6a1a',
  colorBgBase: '#040406',
  colorBgContainer: 'rgba(12, 13, 18, 0.92)',
  colorBgElevated: '#0f1016',
  colorBgSpotlight: '#181a22',
  colorBorder: 'rgba(255, 255, 255, 0.075)',
  colorBorderSecondary: 'rgba(255, 255, 255, 0.05)',
  boxShadow: '0 1px 2px rgba(0, 0, 0, 0.72), 0 24px 48px -28px rgba(0, 0, 0, 0.95)',
  boxShadowSecondary: '0 6px 20px rgba(0, 0, 0, 0.8), 0 0 0 1px rgba(255, 106, 26, 0.24)',
};

/** Opaque container colour per theme — fixed table columns must not ghost. */
const SOLID_SURFACE = {
  light: '#ffffff',
  dark: '#1c1f29',
  ultra: '#0b0c10',
};

const STATISTIC_TOKENS = {
  contentFontSize: 20,
  titleFontSize: 12,
};

function buildComponents(mode: 'light' | 'dark' | 'ultra', brandPrimary?: string): ThemeConfig['components'] {
  const isDark = mode !== 'light';
  const solid = SOLID_SURFACE[mode];
  const primary = brandPrimary || (mode === 'ultra' ? '#ff6a1a' : mode === 'dark' ? '#e85002' : '#d9480f');
  const accentHover = rgba(primary, isDark ? 0.08 : 0.06);
  const accentSelected = rgba(primary, isDark ? 0.2 : 0.12);
  const muted = isDark ? 'rgba(249, 241, 236, 0.74)' : 'rgba(28, 16, 8, 0.7)';
  return {
    Layout: {
      bodyBg: 'transparent',
      headerBg: 'transparent',
      footerBg: 'transparent',
      siderBg: 'transparent',
      triggerBg: 'transparent',
      triggerColor: muted,
      lightSiderBg: 'transparent',
      lightTriggerBg: 'transparent',
      lightTriggerColor: muted,
    },
    Menu: {
      itemBorderRadius: 12,
      itemMarginInline: 10,
      itemMarginBlock: 3,
      itemHeight: 42,
      iconSize: 17,
      collapsedIconSize: 19,
      iconMarginInlineEnd: 12,
      subMenuItemBorderRadius: 10,
      itemBg: 'transparent',
      subMenuItemBg: 'transparent',
      popupBg: mode === 'ultra' ? '#0f1016' : mode === 'dark' ? '#202430' : '#ffffff',
      itemColor: muted,
      itemHoverBg: accentHover,
      itemSelectedBg: accentSelected,
      itemSelectedColor: isDark ? '#ffffff' : '#b83700',
      darkItemBg: 'transparent',
      darkSubMenuItemBg: 'transparent',
      darkPopupBg: mode === 'ultra' ? '#0f1016' : '#202430',
      darkItemColor: muted,
      darkItemHoverBg: accentHover,
      darkItemSelectedBg: accentSelected,
      darkItemSelectedColor: '#ffffff',
      groupTitleColor: isDark ? 'rgba(249, 241, 236, 0.42)' : 'rgba(28, 16, 8, 0.44)',
      groupTitleFontSize: 11,
    },
    Card: {
      headerBg: 'transparent',
      headerFontSize: 15,
      headerHeight: 52,
      paddingLG: 20,
      colorBorderSecondary: mode === 'ultra' ? '#1c1e26' : mode === 'dark' ? '#2b2f3f' : '#e3dbd0',
    },
    Table: {
      colorBgContainer: solid,
      headerBg: rgba(primary, 0.04),
      headerColor: isDark ? 'rgba(249, 241, 236, 0.54)' : 'rgba(28, 16, 8, 0.54)',
      headerSplitColor: 'transparent',
      rowHoverBg: rgba(primary, isDark ? 0.09 : 0.06),
      rowSelectedBg: rgba(primary, isDark ? 0.14 : 0.1),
      rowSelectedHoverBg: rgba(primary, isDark ? 0.18 : 0.14),
      borderColor: mode === 'ultra' ? '#1c1e26' : mode === 'dark' ? '#2b2f3f' : '#e3dbd0',
      cellPaddingBlock: 12,
      cellPaddingInline: 14,
    },
    Button: {
      fontWeight: 600,
      primaryShadow: 'none',
      defaultShadow: 'none',
      dangerShadow: 'none',
      defaultBg: isDark ? 'rgba(255, 255, 255, 0.04)' : 'rgba(255, 255, 255, 0.78)',
      defaultHoverBg: isDark ? 'rgba(255, 122, 24, 0.1)' : '#ffffff',
    },
    Input: {
      activeShadow: `0 0 0 3px ${rgba(primary, isDark ? 0.28 : 0.2)}`,
      hoverBorderColor: primary,
      activeBorderColor: primary,
    },
    InputNumber: {
      activeShadow: `0 0 0 3px ${rgba(primary, isDark ? 0.28 : 0.2)}`,
    },
    Select: {
      optionSelectedBg: accentSelected,
      optionActiveBg: accentHover,
    },
    Modal: {
      contentBg: isDark ? (mode === 'ultra' ? 'rgba(11, 12, 16, 0.97)' : 'rgba(28, 31, 41, 0.96)') : 'rgba(255, 255, 255, 0.98)',
      headerBg: 'transparent',
      footerBg: 'transparent',
      titleFontSize: 18,
      titleLineHeight: 1.3,
    },
    Drawer: {
      colorBgElevated: isDark ? (mode === 'ultra' ? '#07080b' : '#181b24') : '#f6f1e9',
    },
    Tabs: {
      itemColor: muted,
      itemSelectedColor: isDark ? '#ffffff' : '#1c1008',
      itemHoverColor: isDark ? '#ffffff' : '#1c1008',
      inkBarColor: primary,
      titleFontSize: 14,
      horizontalItemGutter: 24,
    },
    Tag: {
      defaultBg: isDark ? 'rgba(255, 140, 66, 0.08)' : 'rgba(67, 20, 7, 0.05)',
    },
    Tooltip: {
      colorBgSpotlight: mode === 'ultra' ? '#181a22' : mode === 'dark' ? '#2b2f3f' : '#1c1612',
    },
    Popover: {
      titleMinWidth: 160,
    },
    Statistic: STATISTIC_TOKENS,
    Progress: {
      remainingColor: isDark ? 'rgba(255, 255, 255, 0.08)' : 'rgba(67, 20, 7, 0.08)',
    },
    Segmented: {
      itemSelectedBg: isDark ? 'rgba(255, 106, 0, 0.26)' : '#ffffff',
      itemSelectedColor: isDark ? '#ffffff' : '#1c1008',
      trackBg: isDark ? 'rgba(255, 255, 255, 0.05)' : 'rgba(67, 20, 7, 0.05)',
    },
    Switch: {
      trackHeight: 22,
      handleSize: 18,
    },
    Pagination: {
      itemActiveBg: 'transparent',
    },
    Alert: {
      withDescriptionPadding: '14px 16px',
    },
    Form: {
      labelColor: muted,
      labelFontSize: 13,
      verticalLabelPadding: '0 0 6px',
    },
    Descriptions: {
      labelBg: isDark ? 'rgba(255, 255, 255, 0.03)' : 'rgba(15, 23, 42, 0.03)',
    },
  };
}

const LIGHT_CONFIG: ThemeConfig = {
  algorithm: antdTheme.defaultAlgorithm,
  token: LIGHT_TOKENS,
  components: buildComponents('light'),
};

const DARK_CONFIG: ThemeConfig = {
  algorithm: antdTheme.darkAlgorithm,
  token: DARK_TOKENS,
  components: buildComponents('dark'),
};

const ULTRA_DARK_CONFIG: ThemeConfig = {
  algorithm: antdTheme.darkAlgorithm,
  token: ULTRA_DARK_TOKENS,
  components: buildComponents('ultra'),
};

export function buildAntdThemeConfig(isDark: boolean, isUltra: boolean, brandPrimary?: string): ThemeConfig {
  const mode = !isDark ? 'light' : isUltra ? 'ultra' : 'dark';
  const base = mode === 'light' ? LIGHT_CONFIG : mode === 'ultra' ? ULTRA_DARK_CONFIG : DARK_CONFIG;
  if (!brandPrimary) return base;
  return {
    ...base,
    token: { ...base.token, colorPrimary: brandPrimary, colorLink: brandPrimary },
    components: buildComponents(mode, brandPrimary),
  };
}

let pauseTimer: number | undefined;
let themeSwitchTimer: number | undefined;

function suppressTransitionsDuringSwitch(): void {
  if (typeof document === 'undefined' || typeof window === 'undefined') return;
  const root = document.documentElement;
  root.setAttribute('data-theme-switching', 'true');
  if (themeSwitchTimer !== undefined) {
    window.clearTimeout(themeSwitchTimer);
  }
  window.requestAnimationFrame(() => {
    themeSwitchTimer = window.setTimeout(() => {
      root.removeAttribute('data-theme-switching');
      themeSwitchTimer = undefined;
    }, 60);
  });
}

export function pauseAnimationsUntilLeave(elementId: string): void {
  document.documentElement.setAttribute('data-theme-animations', 'off');
  if (pauseTimer !== undefined) {
    window.clearTimeout(pauseTimer);
  }
  const el = document.getElementById(elementId);
  const restore = () => {
    document.documentElement.removeAttribute('data-theme-animations');
    if (pauseTimer !== undefined) {
      window.clearTimeout(pauseTimer);
      pauseTimer = undefined;
    }
    el?.removeEventListener('mouseleave', restore);
    el?.removeEventListener('touchend', restore);
  };
  pauseTimer = window.setTimeout(restore, 600);
  if (el) {
    el.addEventListener('mouseleave', restore, { once: true });
    el.addEventListener('touchend', restore, { once: true });
  }
}

interface ThemeContextValue {
  mode: ThemeMode;
  isDark: boolean;
  isUltra: boolean;
  setThemeMode: (mode: ThemeMode) => void;
  cycleTheme: () => void;
  toggleTheme: () => void;
  toggleUltra: () => void;
  antdThemeConfig: ThemeConfig;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setMode] = useState<ThemeMode>(initialMode);
  const [brandTheme, setBrandTheme] = useState('default');
  const [brandColor, setBrandColor] = useState('');

  const isDark = mode !== 'light';
  const isUltra = mode === 'ultra';

  useEffect(() => {
    const onBrandingChange = (event: Event) => {
      const detail = (event as CustomEvent<{ theme?: string; color?: string }>).detail || {};
      const theme = validBrandTheme(detail.theme || 'default');
      const color = validBrandColor(detail.color || '');
      setBrandTheme(theme);
      setBrandColor(color);
    };
    window.addEventListener('phoenix-branding-change', onBrandingChange);
    return () => window.removeEventListener('phoenix-branding-change', onBrandingChange);
  }, []);

  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== STORAGE_DARK && event.key !== STORAGE_ULTRA) return;
      const nextDark = readBool(STORAGE_DARK, true);
      const nextUltra = nextDark && readBool(STORAGE_ULTRA, false);
      suppressTransitionsDuringSwitch();
      setMode(!nextDark ? 'light' : nextUltra ? 'ultra' : 'dark');
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  useEffect(() => {
    applyDom(isDark, isUltra);
    localStorage.setItem(STORAGE_DARK, String(isDark));
    localStorage.setItem(STORAGE_ULTRA, String(isUltra));
  }, [isDark, isUltra]);

  const setThemeMode = useCallback((next: ThemeMode) => {
    suppressTransitionsDuringSwitch();
    setMode(next);
  }, []);
  const cycleTheme = useCallback(
    () => {
      suppressTransitionsDuringSwitch();
      setMode((curr) => (curr === 'light' ? 'dark' : curr === 'dark' ? 'ultra' : 'light'));
    },
    [],
  );
  const toggleTheme = useCallback(
    () => {
      suppressTransitionsDuringSwitch();
      setMode((curr) => (curr === 'light' ? 'dark' : 'light'));
    },
    [],
  );
  const toggleUltra = useCallback(
    () => {
      suppressTransitionsDuringSwitch();
      setMode((curr) => (curr === 'ultra' ? 'dark' : 'ultra'));
    },
    [],
  );

  const brandPrimary = brandColor || BRAND_ACCENTS[brandTheme];
  const antdThemeConfig = useMemo(() => buildAntdThemeConfig(isDark, isUltra, brandPrimary), [isDark, isUltra, brandPrimary]);

  const value = useMemo<ThemeContextValue>(
    () => ({ mode, isDark, isUltra, setThemeMode, cycleTheme, toggleTheme, toggleUltra, antdThemeConfig }),
    [mode, isDark, isUltra, setThemeMode, cycleTheme, toggleTheme, toggleUltra, antdThemeConfig],
  );

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) throw new Error('useTheme must be used inside <ThemeProvider>');
  return ctx;
}
