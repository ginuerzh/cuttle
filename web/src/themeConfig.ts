import { theme } from 'antd';
import type { ThemeConfig } from 'antd';

// Ant Design draws checked controls with a white glyph, so dark mode needs a
// control primary that keeps at least 3:1 against white in resting and hover states.
const DARK_CONTROL_PRIMARY = '#3b6fd4';
const DARK_CONTROL_PRIMARY_HOVER = '#4c8df6';

export function buildM3Theme(isDark: boolean): ThemeConfig {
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
      ...(isDark
        ? {
            Checkbox: {
              colorPrimary: DARK_CONTROL_PRIMARY,
              colorPrimaryHover: DARK_CONTROL_PRIMARY_HOVER,
            },
            Radio: {
              colorPrimary: DARK_CONTROL_PRIMARY,
              colorPrimaryHover: DARK_CONTROL_PRIMARY_HOVER,
            },
            Switch: {
              colorPrimary: DARK_CONTROL_PRIMARY,
              colorPrimaryHover: DARK_CONTROL_PRIMARY_HOVER,
            },
          }
        : {}),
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
