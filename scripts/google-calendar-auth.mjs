// Issues a Google Calendar (read-only) refresh token and installs the three
// GOOGLE_* variables into ser8's server.env over ssh. Run it again when the
// token expires (OAuth apps in "Testing" expire refresh tokens after 7 days).
//
//   1. Google Cloud console > Google Auth Platform > Clients: create (or reuse) a
//      "Desktop app" client and download its JSON into your Downloads folder.
//   2. node scripts/google-calendar-auth.mjs
//   3. Open the printed URL in a browser signed in as a test user and allow access.
//   4. sudo systemctl restart dashboard on ser8, then delete the downloaded JSON.
//
// Secrets are never printed; they go only to the ssh pipe. Override the target
// with SER8_HOST and SER8_ENV (defaults match docs/architecture.md).
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';

const HOST = process.env.SER8_HOST ?? 'ser8';
const REMOTE_ENV = process.env.SER8_ENV ?? '/home/dashboard/dashboard-web-sZSNs3WV/server.env';
const downloads = path.join(os.homedir(), 'Downloads');

const files = fs.readdirSync(downloads).filter((name) => /^client_secret_.*\.json$/.test(name));
if (files.length === 0) {
  console.error('No client_secret_*.json in', downloads);
  process.exit(1);
}
const newest = files
  .map((name) => ({ name, at: fs.statSync(path.join(downloads, name)).mtimeMs }))
  .sort((a, b) => b.at - a.at)[0].name;
const { installed } = JSON.parse(fs.readFileSync(path.join(downloads, newest), 'utf8'));
const { client_id: clientId, client_secret: clientSecret } = installed;

const server = http.createServer(async (req, res) => {
  const code = new URL(req.url, 'http://127.0.0.1').searchParams.get('code');
  if (!code) {
    res.end('waiting');
    return;
  }
  const redirect = `http://127.0.0.1:${server.address().port}`;
  const response = await fetch('https://oauth2.googleapis.com/token', {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({
      code,
      client_id: clientId,
      client_secret: clientSecret,
      redirect_uri: redirect,
      grant_type: 'authorization_code',
    }),
  });
  const body = await response.json();
  if (!body.refresh_token) {
    res.end('No refresh token received.');
    console.error('No refresh token:', response.status, body.error ?? '');
    process.exit(1);
  }
  const lines = `GOOGLE_CLIENT_ID=${clientId}\nGOOGLE_CLIENT_SECRET=${clientSecret}\nGOOGLE_REFRESH_TOKEN=${body.refresh_token}\n`;
  const remote =
    `touch ${REMOTE_ENV} && sed -i '/^GOOGLE_CLIENT_ID=/d;/^GOOGLE_CLIENT_SECRET=/d;/^GOOGLE_REFRESH_TOKEN=/d' ${REMOTE_ENV}` +
    ` && cat >> ${REMOTE_ENV} && chmod 600 ${REMOTE_ENV}`;
  const result = spawnSync('ssh', [HOST, remote], { input: lines, encoding: 'utf8' });
  res.end(result.status === 0 ? 'Done. You can close this tab.' : 'ssh failed.');
  console.log(result.status === 0 ? `Installed into ${HOST}:${REMOTE_ENV}` : 'ssh failed');
  process.exit(result.status === 0 ? 0 : 1);
});

server.listen(0, '127.0.0.1', () => {
  const auth = new URL('https://accounts.google.com/o/oauth2/v2/auth');
  auth.search = new URLSearchParams({
    client_id: clientId,
    redirect_uri: `http://127.0.0.1:${server.address().port}`,
    response_type: 'code',
    scope: 'https://www.googleapis.com/auth/calendar.readonly',
    access_type: 'offline',
    prompt: 'consent',
  }).toString();
  console.log('Open this URL and allow access:\n' + auth);
});
setTimeout(() => {
  console.error('Timed out');
  process.exit(2);
}, 10 * 60 * 1000);
