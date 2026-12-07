#!/usr/bin/env node
/**
 * Tiny static server for local preview of dist/.
 *
 *   node serve.mjs            serve the last build
 *   node serve.mjs --watch    rebuild when specs/ or src/ change
 */

import http from 'node:http';
import path from 'node:path';
import { createReadStream, watch } from 'node:fs';
import { stat } from 'node:fs/promises';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const siteDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(siteDir, '..');
const distDir = path.join(siteDir, 'dist');
const port = Number(process.env.PORT || 4173);
const watchMode = process.argv.includes('--watch');

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.md': 'text/markdown; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.proto': 'text/plain; charset=utf-8',
  '.tla': 'text/plain; charset=utf-8',
  '.cfg': 'text/plain; charset=utf-8',
  '.ps1': 'text/plain; charset=utf-8',
  '.toml': 'text/plain; charset=utf-8',
};

async function resolveFile(pathname) {
  const candidates = [];
  const clean = path.normalize(pathname).replace(/^(\.\.[/\\])+/, '');
  const base = path.join(distDir, clean);
  candidates.push(base);

  if (!path.extname(base)) {
    candidates.push(`${base}.html`);
    candidates.push(path.join(base, 'index.html'));
  }

  for (const candidate of candidates) {
    if (!candidate.startsWith(distDir)) continue;
    try {
      const info = await stat(candidate);
      if (info.isFile()) return candidate;
    } catch {
      /* try the next candidate */
    }
  }
  return null;
}

const server = http.createServer(async (request, response) => {
  let pathname;
  try {
    pathname = decodeURIComponent(new URL(request.url, 'http://localhost').pathname);
  } catch {
    response.writeHead(400).end('Bad request');
    return;
  }

  if (pathname.endsWith('/')) pathname += 'index.html';

  const file = await resolveFile(pathname);
  if (!file) {
    const notFound = path.join(distDir, '404.html');
    const hasNotFound = await stat(notFound).then(() => true).catch(() => false);
    response.writeHead(404, { 'Content-Type': 'text/html; charset=utf-8' });
    if (hasNotFound) createReadStream(notFound).pipe(response);
    else response.end('<h1>404</h1><p>Not found. Run <code>npm run build</code> first.</p>');
    return;
  }

  response.writeHead(200, {
    'Content-Type': MIME[path.extname(file).toLowerCase()] ?? 'application/octet-stream',
    'Cache-Control': 'no-store',
  });
  createReadStream(file).pipe(response);
});

server.listen(port, () => {
  console.log(`Docs preview: http://localhost:${port}`);
  if (watchMode) console.log('Watching specs/ and src/ for changes…');
});

if (watchMode) {
  let timer = null;
  let building = false;
  let pending = false;

  const rebuild = () => {
    if (building) {
      pending = true;
      return;
    }
    building = true;
    const child = spawn(process.execPath, [path.join(siteDir, 'build.mjs')], { stdio: 'inherit', cwd: siteDir });
    child.on('exit', () => {
      building = false;
      if (pending) {
        pending = false;
        rebuild();
      }
    });
  };

  const schedule = () => {
    clearTimeout(timer);
    timer = setTimeout(rebuild, 180);
  };

  watch(path.join(repoRoot, 'specs'), { recursive: true }, schedule);
  watch(path.join(siteDir, 'src'), { recursive: true }, schedule);
  watch(path.join(siteDir, 'build.mjs'), schedule);
}
