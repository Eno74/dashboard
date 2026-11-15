import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import 'react-grid-layout/css/styles.css';
import App from './App.tsx';
import { startApp } from './bootstrap.ts';
import { registerServiceWorker } from './registerServiceWorker.ts';
import './style.css';
import './start/start.css';

startApp();
registerServiceWorker();

const root = document.getElementById('root');
if (root === null) throw new Error('#root is missing from index.html');
createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
