import React from 'react';
import ReactDOM from 'react-dom/client';
import App from './App';
import './styles.css';

// 换版兜底：已打开的旧版页面在换版后点进未加载过的懒加载页，会按旧 hash 取
// chunk（服务端合并保留旧 chunk 时一般可达）；万一取不到（preloadError），
// 自动整页刷新一次拿新版入口，避免白屏要用户手动重载。sessionStorage 防循环。
window.addEventListener('vite:preloadError', () => {
  const KEY = 'mibui-preload-reloaded';
  if (sessionStorage.getItem(KEY)) return;
  sessionStorage.setItem(KEY, '1');
  window.location.reload();
});

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
