import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import express, { type RequestHandler } from 'express';
import { createStore } from './server/store.ts';
import { createApiRouter } from './server/routes.ts';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

async function startServer(): Promise<void> {
  const app = express();
  const store = createStore(__dirname);

  app.disable('x-powered-by');
  app.use(
    '/api',
    express.json({ limit: '10mb' }),
    express.urlencoded({ extended: true }),
    createApiRouter(store),
  );

  const isProd = process.env.NODE_ENV === 'production';
  const distDir = path.join(__dirname, 'frontend', 'dist');

  if (isProd && fs.existsSync(path.join(distDir, 'index.html'))) {
    app.use(express.static(distDir, { index: false }));
    app.use((req, res, next) => {
      if ((req.method === 'GET' || req.method === 'HEAD') && !req.path.startsWith('/api')) {
        res.sendFile(path.join(distDir, 'index.html'));
        return;
      }
      next();
    });
  } else {
    const viteEntry = pathToFileURL(
      path.join(__dirname, 'frontend', 'node_modules', 'vite', 'dist', 'node', 'index.js'),
    ).href;
    const viteModule = (await import(/* @vite-ignore */ viteEntry)) as {
      createServer: (opts: Record<string, unknown>) => Promise<{
        middlewares: RequestHandler;
      }>;
    };
    const vite = await viteModule.createServer({
      root: path.join(__dirname, 'frontend'),
      configFile: path.join(__dirname, 'frontend', 'vite.config.ts'),
      appType: 'spa',
      server: {
        middlewareMode: true,
        allowedHosts: true,
        hmr: false,
      },
    });
    app.use(vite.middlewares);
  }

  const port = Number(process.env.PORT) || 3000;
  app.listen(port, '0.0.0.0', () => {
    console.log(`mibui-fusion listening on http://0.0.0.0:${port}`);
  });
}

startServer().catch((err) => {
  console.error('Failed to start server:', err);
  process.exit(1);
});
