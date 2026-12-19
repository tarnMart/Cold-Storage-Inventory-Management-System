import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  server: { host: '0.0.0.0', port: 5173, proxy: { '/api': process.env.API_URL ?? 'http://localhost:8000' } },
  // 相对路径：可部署在任意前缀之后（反向代理子路径、预览网关）
  base: './',
  build: { chunkSizeWarningLimit: 3000 },
});
