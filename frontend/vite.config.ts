/**
 * Defines Vite frontend build and dev-server behavior.
 * Keeps this module's responsibility visible before implementation details.
 */
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig, loadEnv } from 'vite';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const apiTarget = env.VITE_API_URL || 'http://backend:8080';
  const wsTarget = apiTarget.replace(/^http/i, 'ws');

  return {
    plugins: [react(), tailwindcss()],
    server: {
      host: '0.0.0.0',
      port: 3000,
      proxy: {
        '/api/v1/ws': {
          target: wsTarget,
          changeOrigin: true,
          xfwd: true,
          ws: true,
        },
        '/api': {
          target: apiTarget,
          changeOrigin: true,
          xfwd: true,
          ws: true,
        },
      },
    },
    build: {
      assetsInlineLimit: 0,
      rolldownOptions: {
        output: {
          codeSplitting: {
            groups: [
              {
                name: 'react-vendor',
                priority: 30,
                test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/,
              },
              {
                name: 'echarts-vendor',
                priority: 25,
                test: /node_modules[\\/](echarts|zrender)[\\/]/,
              },
              {
                name: 'reactflow-vendor',
                priority: 20,
                test: /node_modules[\\/]@xyflow[\\/]/,
              },
              {
                name: 'grid-layout-vendor',
                priority: 18,
                test: /node_modules[\\/](react-grid-layout|react-draggable|react-resizable)[\\/]/,
              },
              {
                name: 'd3-vendor',
                priority: 15,
                test: /node_modules[\\/]d3-[^\\/]+[\\/]/,
              },
              {
                name: 'vendor',
                priority: 10,
                test: /node_modules[\\/]/,
              },
            ],
          },
        },
      },
    },
  };
});
