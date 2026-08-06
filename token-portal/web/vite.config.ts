import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  build: {
    // 产物直接落到 Go embed 目录，构建完即被编译进二进制。
    // 相对 web/ 解析：本地为 token-portal/internal/...，
    // Docker 内 WORKDIR=/web 故为 /internal/...（Dockerfile 按此路径拷贝）。
    outDir: '../internal/feature/viewer/static',
    emptyOutDir: true,
    // 单页应用，无需 sourcemap 进生产镜像
    sourcemap: false,
    rollupOptions: {
      output: {
        // 把体积大且极少变动的依赖切成独立 chunk，发版时能命中浏览器缓存。
        //
        // 用函数而非对象形式：对象形式下 react 会被 antd 的依赖图吸收，
        // 产出一个 0 字节的空 chunk。按模块路径判断可确保归属正确。
        manualChunks(id) {
          if (!id.includes('node_modules')) return;
          if (/[\\/]node_modules[\\/](react|react-dom|scheduler)[\\/]/.test(id)) {
            return 'react';
          }
          if (/[\\/]node_modules[\\/](antd|@ant-design|rc-[^\\/]+)[\\/]/.test(id)) {
            return 'antd';
          }
        },
      },
    },
  },
  server: {
    port: 5173,
    // 开发时把 API 转给本地后端，前端可独立热更新
    proxy: {
      '/api': 'http://localhost:3003',
    },
  },
});
