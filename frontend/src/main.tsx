import { createRoot } from 'react-dom/client';
import { RouterProvider } from 'react-router-dom';
import { ConfigProvider, message } from 'antd';
import { useTranslation } from 'react-i18next';
import 'antd/dist/reset.css';
import '@fontsource-variable/inter';
import '@fontsource-variable/vazirmatn';
import '@fontsource-variable/jetbrains-mono';
import '@/styles/theme.css';
import '@/styles/utils.css';
import '@/styles/page-shell.css';
import '@/styles/page-cards.css';

import { setupAxios } from '@/api/axios-init';
import { isRtlLanguage, readyI18n } from '@/i18n/react';
import { ThemeProvider, useTheme } from '@/hooks/useTheme';
import { QueryProvider } from '@/api/QueryProvider';
import { registerPwaServiceWorker } from '@/hooks/usePwaInstall';
import { router } from '@/routes';

setupAxios();
registerPwaServiceWorker();

const messageContainer = document.getElementById('message');
if (messageContainer) {
  message.config({ getContainer: () => messageContainer });
}

readyI18n().then(() => {
  const root = document.getElementById('app');
  if (root) {
    function DirectionProvider({ children }: { children: React.ReactNode }) {
      const { i18n } = useTranslation();
      const { antdThemeConfig } = useTheme();
      const dir = isRtlLanguage(i18n.resolvedLanguage || i18n.language) ? 'rtl' : 'ltr';
      return <ConfigProvider direction={dir} theme={antdThemeConfig}>{children}</ConfigProvider>;
    }

    createRoot(root).render(
      <ThemeProvider>
        <DirectionProvider>
          <QueryProvider>
            <RouterProvider router={router} />
          </QueryProvider>
        </DirectionProvider>
      </ThemeProvider>,
    );
  }
});
