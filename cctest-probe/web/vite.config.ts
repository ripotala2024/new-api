import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  build: {
    // 产物直接落到 Go embed 目录（internal/web/dist），构建完即被编译进二进制。
    // 相对 web/ 解析：本地为 cctest-probe/internal/web/dist，
    // Docker 内 WORKDIR=/web 故为 /internal/web/dist。
    outDir: '../internal/web/dist',
    // 不清空目录：该目录里有 .gitkeep 占位文件，它让后端能在前端构建之前
    // 独立编译（go:embed 要求目录存在）。emptyOutDir 会连它一起删掉，
    // 于是 go build 报 "pattern all:dist: no matching files"。
    // 代价是旧的 hash 文件名产物会残留，由 CI/Dockerfile 的干净检出规避。
    emptyOutDir: false,
    sourcemap: false,
    rollupOptions: {
      output: {
        // 把体积大且极少变动的依赖切成独立 chunk，发版时能命中浏览器缓存。
        // 用函数而非对象形式：对象形式下 react 会被 antd 的依赖图吸收，
        // 产出一个空 chunk。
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
    port: 5273,
    proxy: {
      '/api': 'http://localhost:3100',
    },
  },
});
