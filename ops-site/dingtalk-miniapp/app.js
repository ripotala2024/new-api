App({
  globalData: {
    apiBaseUrl: 'https://ops.example.com',
    corpId: '',
    user: null,
    bootstrap: null
  },

  onLaunch() {
    // 首屏页面按需调用 ensureSession，避免启动阶段出现空白等待。
  }
});
