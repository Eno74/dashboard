import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import 'react-grid-layout/css/styles.css';
import App from './App.tsx';
import { startApp } from './bootstrap.ts';
import { applyEntryTuning } from './space/entryTuning.ts';
import { registerServiceWorker } from './registerServiceWorker.ts';
import './style.css';
import './styles/layout.css';
import './styles/shared.css';
import './start/start.css';
import './dashboard/dashboard.css';
import './hackathons/hackathons.css';
import './mail/mail.css';
import './serverstatus/serverstatus.css';
import './palette/palette.css';
import './widgets/widgets.css';

startApp();
applyEntryTuning(document.documentElement);
registerServiceWorker();

const root = document.getElementById('root');
if (root === null) throw new Error('#root is missing from index.html');
createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
