App({
  globalData: {
    apiBaseUrl: '',
    corpId: '',
    user: null,
    bootstrap: null
  },

  onLaunch() {
    // 运行 npm run dev/preview/upload 时由 scripts/run-ding.js 注入 .env 配置。
  }
});
