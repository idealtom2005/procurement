// 全站外观的"参数"：颜色、圆角、字体都在这里定一次，antd 的组件跟着变；antd 管不到的（毛玻璃、动效）在 styles.css。
import type { ThemeConfig } from 'antd'

export const theme: ThemeConfig = {
  token: {
    colorPrimary: '#0a6cff',
    colorInfo: '#0a6cff',
    colorSuccess: '#1fa463',
    colorWarning: '#f08c00',
    colorError: '#e5383b',
    colorLink: '#0a5fe0',
    colorText: '#1c1c22',
    colorTextSecondary: '#62656f',
    colorBorder: '#dcdfe8',
    colorBorderSecondary: '#eceef4',
    borderRadius: 12,
    borderRadiusLG: 18,
    borderRadiusSM: 9,
    controlHeight: 36,
    controlHeightSM: 28,
    fontFamily: '-apple-system, "SF Pro Text", "Segoe UI Variable Text", "Segoe UI", "PingFang SC", "Microsoft YaHei UI", "Microsoft YaHei", sans-serif',
    boxShadowSecondary: '0 18px 50px rgba(31, 41, 80, .18), 0 2px 8px rgba(31, 41, 80, .06)',
  },
  components: {
    Button: { borderRadius: 999, borderRadiusSM: 999, borderRadiusLG: 999, primaryShadow: '0 6px 16px rgba(10, 108, 255, .28)', defaultShadow: 'none', fontWeight: 500,
      defaultBg: 'rgba(118, 118, 128, .13)', defaultBorderColor: 'transparent', defaultHoverBg: 'rgba(10, 108, 255, .1)', defaultHoverBorderColor: 'transparent' },
    Card: { borderRadiusLG: 24, headerFontSize: 20, headerFontSizeSM: 16, headerHeight: 68, headerHeightSM: 52, bodyPaddingSM: 20, headerPaddingSM: 20 },
    Table: { headerBg: 'transparent', headerSplitColor: 'transparent', headerColor: '#62656f', cellPaddingBlock: 7, rowHoverBg: 'rgba(10, 108, 255, .05)', borderColor: '#eceef4' },
    Menu: { itemBg: 'transparent', itemHeight: 44, itemBorderRadius: 14, itemSelectedBg: 'rgba(10, 108, 255, .12)', itemSelectedColor: '#0a4fc4', itemHoverBg: 'rgba(28, 28, 34, .05)', activeBarBorderWidth: 0 },
    Modal: { borderRadiusLG: 28, titleFontSize: 18 },
    Segmented: { trackBg: 'rgba(118, 118, 128, .14)', trackPadding: 3, borderRadius: 12, itemSelectedBg: '#fff' },
  },
}

// 图标底色：和 iOS"设置"里一样，每类功能一个颜色
export const TINT = {
  blue: ['#4aa8ff', '#0a6cff'],
  indigo: ['#8b88f8', '#5a55e0'],
  purple: ['#c98bf5', '#9a45dd'],
  pink: ['#ff7fa4', '#ec3b6d'],
  orange: ['#ffb54a', '#f58200'],
  green: ['#5cd68a', '#1fa463'],
  teal: ['#5fd3e0', '#1a9db4'],
  slate: ['#a3abbd', '#6b7488'],
} as const
export type Tint = keyof typeof TINT
