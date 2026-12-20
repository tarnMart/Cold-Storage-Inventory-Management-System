import { theme, type ThemeConfig } from 'antd';
import { themeQuartz } from 'ag-grid-community';

// 冷链品牌色：冰川蓝；状态色统一：稳定/合格=绿，预警=橙，阻断=红
export const BRAND = '#1062d6';
export const SIDER_BG = '#0b1f3a';

export const antdTheme: ThemeConfig = {
  // 不用紧凑算法：紧凑模式下小号字只有 11px，作业现场看不清
  algorithm: theme.defaultAlgorithm,
  token: {
    colorPrimary: BRAND,
    colorInfo: BRAND,
    colorSuccess: '#16a34a',
    colorWarning: '#f59e0b',
    colorError: '#dc2626',
    borderRadius: 8,
    fontSize: 14,
    fontSizeSM: 13,
    controlHeight: 34,
    colorBgLayout: '#f4f7fb',
    colorBorderSecondary: '#e8edf4',
    boxShadowTertiary: '0 1px 2px rgba(15,23,42,.04), 0 4px 16px rgba(15,23,42,.06)',
    fontFamily: '-apple-system, "PingFang SC", "Microsoft YaHei", "Segoe UI", Roboto, sans-serif',
  },
  components: {
    Layout: { siderBg: SIDER_BG, headerBg: '#ffffff', headerHeight: 52, headerPadding: '0 20px' },
    Menu: { darkItemBg: 'transparent', darkSubMenuItemBg: 'transparent', darkItemSelectedBg: 'rgba(56,189,248,.16)', darkItemSelectedColor: '#e0f2fe',
      darkItemColor: 'rgba(203,213,225,.75)', darkItemHoverBg: 'rgba(148,163,184,.1)', darkGroupTitleColor: 'rgba(148,163,184,.55)', itemHeight: 40, itemBorderRadius: 10, itemMarginInline: 10 },
    Card: { headerFontSize: 15, borderRadiusLG: 14 },
    Button: { primaryShadow: '0 6px 16px rgba(16,98,214,.28)', borderRadius: 8 },
    Table: { headerBg: '#f6f8fc', headerColor: '#475569', rowHoverBg: '#f2f7ff', borderRadiusLG: 12, cellPaddingBlockSM: 7, cellPaddingInlineSM: 10 },
    Tabs: { itemSelectedColor: BRAND, inkBarColor: BRAND },
    Statistic: { contentFontSize: 26 },
  },
};

export const gridTheme = themeQuartz.withParams({
  accentColor: BRAND,
  fontSize: 14,
  headerFontSize: 13,
  headerBackgroundColor: '#f5f7fb',
  headerTextColor: '#475569',
  rowHeight: 38,
  headerHeight: 38,
  borderColor: '#e8edf4',
  wrapperBorderRadius: 12,
  rowHoverColor: '#f2f7ff',
  selectedRowBackgroundColor: '#e8f1ff',
  oddRowBackgroundColor: '#fbfcfe',
  fontFamily: 'inherit',
});

export const ZONE_COLOR: Record<string, string> = { DEEP_FREEZE: 'purple', FROZEN: 'blue', CHILLED: 'cyan', STAGING: 'default' };
