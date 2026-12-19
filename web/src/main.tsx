import React from 'react';
import ReactDOM from 'react-dom/client';
import { ConfigProvider, theme } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import enUS from 'antd/locale/en_US';
import 'antd/dist/reset.css';
import '@xyflow/react/dist/style.css';
import './styles.css';
import App from './App';
import { ThemeProvider, useTheme } from './theme';
import { I18nProvider, useI18n } from './i18n';

function buildM3Theme(isDark: boolean) {
  return {
    algorithm: isDark ? theme.darkAlgorithm : theme.defaultAlgorithm,
    token: {
      colorPrimary: isDark ? '#a8c7fa' : '#0b57d0',
      colorBgLayout: isDark ? '#0e1218' : '#f8faff',
      colorBgContainer: isDark ? '#1b222e' : '#ffffff',
      colorBgElevated: isDark ? '#242d3d' : '#ffffff',
      colorBorder: isDark ? '#2c3546' : '#dce3ee',
      colorBorderSecondary: isDark ? '#242d3d' : '#e6ecf5',
      colorText: isDark ? '#e4e9f2' : '#171c26',
      colorTextSecondary: isDark ? '#9aa6ba' : '#505a6d',
      borderRadius: 14,
      borderRadiusLG: 20,
      borderRadiusSM: 10,
      controlHeight: 38,
      controlHeightSM: 32,
      controlHeightLG: 44,
    },
    components: {
      Button: {
        borderRadius: 9999,
        borderRadiusSM: 9999,
        borderRadiusLG: 9999,
        paddingInline: 18,
        paddingInlineSM: 14,
        primaryColor: isDark ? '#062e6f' : '#ffffff',
        fontWeight: 600,
      },
      Segmented: {
        borderRadius: 9999,
        borderRadiusSM: 9999,
        trackBg: isDark ? '#141922' : '#f1f5fc',
        itemSelectedBg: isDark ? '#1f4074' : '#d3e3fd',
        itemSelectedColor: isDark ? '#d3e3fd' : '#041e49',
        itemColor: isDark ? '#9aa6ba' : '#505a6d',
        trackPadding: 4,
      },
      Tag: {
        borderRadiusSM: 9999,
      },
      Card: {
        borderRadiusLG: 20,
        colorBgContainer: isDark ? '#1b222e' : '#ffffff',
      },
      Modal: {
        borderRadiusLG: 24,
      },
      Drawer: {
        colorBgElevated: isDark ? '#1b222e' : '#ffffff',
      },
      Input: {
        borderRadius: 9999,
        borderRadiusSM: 9999,
        paddingInline: 14,
      },
      Select: {
        borderRadius: 9999,
        borderRadiusSM: 9999,
      },
    },
  };
}

function ThemedConfigProvider({ children }: { children: React.ReactNode }) {
  const { resolved } = useTheme();
  const { lang } = useI18n();
  return (
    <ConfigProvider
      locale={lang === 'zh-CN' ? zhCN : enUS}
      theme={buildM3Theme(resolved === 'dark')}
    >
      {children}
    </ConfigProvider>
  );
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <I18nProvider>
      <ThemeProvider>
        <ThemedConfigProvider>
          <App />
        </ThemedConfigProvider>
      </ThemeProvider>
    </I18nProvider>
  </React.StrictMode>,
);
