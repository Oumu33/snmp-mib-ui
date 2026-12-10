import path from 'node:path';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

// 前端构建产物自包含（禁公网 CDN/在线字体）；/api 代理到平台后端（127.0.0.1:18080）。
const proxy = {
  '/api': {
    target: 'http://127.0.0.1:18080',
    changeOrigin: true,
  },
};

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { '@': path.resolve(__dirname, './src') },
  },
  server: { host: '0.0.0.0', port: 3000, allowedHosts: true, proxy },
  preview: { host: '0.0.0.0', port: 3000, allowedHosts: true, proxy },
  build: {
    rollupOptions: {
      output: {
        // 大依赖分包：图表栈（Tremor/Recharts）、关系图画布（G6）、React 运行时各自成块
        manualChunks: {
          'vendor-react': ['react', 'react-dom', 'react-router-dom'],
          'vendor-charts': ['@tremor/react', 'recharts'],
          'vendor-g6': ['@antv/g6'],
        },
      },
    },
  },
});
