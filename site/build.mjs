#!/usr/bin/env node
/**
 * Static documentation build.
 *
 * Reads Markdown from ../specs plus a few root documents, renders one HTML page
 * per document, computes backlinks and a client-side search index, and emits a
 * self-contained site in dist/ that can be served by Cloudflare Pages.
 */

import { readFile, writeFile, mkdir, rm, readdir, copyFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { Marked } from 'marked';

const siteDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(siteDir, '..');
const distDir = path.join(siteDir, 'dist');
const specsDir = path.join(repoRoot, 'specs');
const ROOT_DOCUMENTS = ['README.md', 'DESIGN.md', 'GLOSSARY.md'];
const SITE_NAME = 'Crawler docs';

const GROUP_LABELS = {
  'platform-monorepo': 'Platform monorepo',
  'automatic-proxy-gathering': 'Automatic proxy gathering',
  'checkpoint-recovery': 'Checkpoint recovery',
  'client-side-discovery': 'Client-side discovery',
  'database-management-dashboard': 'Database management dashboard',
  'job-dashboard': 'Job dashboard',
  project: 'Project',
};

const FILE_ORDER = ['README.MD', 'PRODUCT.MD', 'SPEC.MD', 'TECH.MD', 'DESIGN.MD', 'CURRENT_STATE.MD', 'RESEARCH.MD'];

const GROUP_SUMMARIES = {
  'platform-monorepo':
    'Runtime boundaries, contracts, data and state models, and the delivery plan for the public catalog, admin platform, and managed runners.',
};

const SHORT_TITLES = {
  'specs/platform-monorepo/README.md': 'Overview',
  'specs/platform-monorepo/ARCHITECTURE.md': 'Architecture',
  'specs/platform-monorepo/DECISIONS.md': 'Decisions',
  'specs/platform-monorepo/INTERFACES.md': 'Interfaces',
  'specs/platform-monorepo/DATA_MODEL.md': 'Data model',
  'specs/platform-monorepo/STATE_MODEL.md': 'State model',
  'specs/platform-monorepo/OPERATIONS.md': 'Operations',
  'specs/platform-monorepo/MIGRATION.md': 'Migration',
  'specs/platform-monorepo/CAPABILITY_MAP.md': 'Capability map',
  'specs/platform-monorepo/IMPLEMENTATION_PLAN.md': 'Implementation plan',
  'specs/platform-monorepo/RESEARCH.md': 'Research',
  'specs/platform-monorepo/STATECHART.md': 'Lease safety model',
  'specs/platform-monorepo/PROVIDER_POLICY.md': 'Provider policy',
};

const START_HERE = [
  'specs/platform-monorepo/ARCHITECTURE.md',
  'specs/platform-monorepo/DECISIONS.md',
  'specs/platform-monorepo/INTERFACES.md',
  'specs/platform-monorepo/IMPLEMENTATION_PLAN.md',
];

const marked = new Marked({ gfm: true });

const warnings = [];
const backlinks = new Map();

/* ------------------------------------------------------------------ files */

async function walk(dir) {
  const entries = await readdir(dir, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    if (entry.name === 'node_modules' || entry.name.startsWith('.')) continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) files.push(...(await walk(full)));
    else if (entry.isFile()) files.push(full);
  }
  return files;
}

function toPosix(value) {
  return value.split(path.sep).join('/');
}

function groupKeyOf(rel) {
  const parts = rel.split('/');
  if (parts[0] === 'specs' && parts.length > 2) return parts[1];
  return 'project';
}

function groupLabel(key) {
  return GROUP_LABELS[key] ?? key.replace(/[-_]/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
}

function navTitle(doc) {
  return SHORT_TITLES[doc.rel] ?? doc.title;
}

function docSlug(rel) {
  return rel
    .replace(/\.md$/i, '')
    .replace(/^specs\//, '')
    .toLowerCase()
    .split('/')
    .map((part) => part.replace(/_/g, '-').replace(/[^a-z0-9.-]+/g, '-'))
    .join('/');
}

/* -------------------------------------------------------------- markdown */

const escapeHtml = (value) =>
  value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

const decodeEntities = (value) =>
  value
    .replace(/&nbsp;/g, ' ')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&amp;/g, '&');

function stripInline(value) {
  return value
    .replace(/`([^`]*)`/g, '$1')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[*_~]/g, '')
    .trim();
}

function firstHeading(markdown) {
  const match = markdown.match(/^#\s+(.+)$/m);
  return match ? stripInline(match[1]) : 'Untitled';
}

function summaryOf(markdown) {
  const lines = markdown.split(/\r?\n/);
  const buffer = [];
  for (const line of lines) {
    const trimmed = line.trim();
    if (!trimmed) {
      if (buffer.length) break;
      continue;
    }
    if (/^#{1,6}\s/.test(trimmed)) {
      if (buffer.length) break;
      continue;
    }
    if (/^(```|~~~|\||[-*+]\s|\d+\.\s|>)/.test(trimmed)) {
      if (buffer.length) break;
      continue;
    }
    buffer.push(trimmed);
  }

  const text = stripInline(buffer.join(' '));
  if (text.length <= 170) return text;

  const cut = text.slice(0, 170);
  const sentence = cut.lastIndexOf('. ');
  if (sentence > 60) return cut.slice(0, sentence + 1);
  const space = cut.lastIndexOf(' ');
  return `${cut.slice(0, space > 0 ? space : 170)}…`;
}

function plainText(markdown) {
  return markdown
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/!\[[^\]]*\]\([^)]*\)/g, ' ')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/[*_>#|~]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
}

/** GitHub-flavoured heading slug, minus the unicode edge cases. */
function slugify(text) {
  return text
    .toLowerCase()
    .replace(/[\u2000-\u206f\u2e00-\u2e7f\\'!"#$%&()*+,./:;<=>?@[\]^`{|}~]/g, '')
    .trim()
    .replace(/\s+/g, '-');
}

/* ------------------------------------------------------------------ load */

const markdownFiles = (await walk(specsDir)).filter((file) => file.toLowerCase().endsWith('.md'));
for (const name of ROOT_DOCUMENTS) {
  const full = path.join(repoRoot, name);
  if (existsSync(full)) markdownFiles.push(full);
}

const docs = [];
for (const abs of markdownFiles) {
  const rel = toPosix(path.relative(repoRoot, abs));
  const markdown = await readFile(abs, 'utf8');
  const slug = docSlug(rel);
  docs.push({
    abs,
    rel,
    markdown,
    slug,
    url: `docs/${slug}.html`,
    groupKey: groupKeyOf(rel),
    title: firstHeading(markdown),
    summary: summaryOf(markdown),
    minutes: Math.max(1, Math.round(plainText(markdown).split(/\s+/).filter(Boolean).length / 220)),
    headings: [],
    html: '',
  });
  backlinks.set(rel, new Set());
}

const byRel = new Map(docs.map((doc) => [doc.rel, doc]));
const byRelLower = new Map(docs.map((doc) => [doc.rel.toLowerCase(), doc]));

const assetFiles = new Set(
  (await walk(specsDir))
    .map((abs) => toPosix(path.relative(repoRoot, abs)))
    .filter((rel) => !rel.toLowerCase().endsWith('.md')),
);

/* ------------------------------------------------------------- rendering */

function resolveLink(value, doc) {
  if (!value || value.startsWith('#')) return null;

  if (/^(?:[a-z][a-z0-9+.-]*:|\/\/)/i.test(value)) {
    return /^https?:/i.test(value) ? { href: value, external: true } : { href: value, external: false };
  }

  const hashIndex = value.indexOf('#');
  const rawPath = hashIndex === -1 ? value : value.slice(0, hashIndex);
  const hash = hashIndex === -1 ? '' : value.slice(hashIndex);
  if (!rawPath) return null;

  let decoded = rawPath;
  try {
    decoded = decodeURIComponent(rawPath);
  } catch {
    /* keep the raw value */
  }

  const targetRel = path.posix.normalize(path.posix.join(path.posix.dirname(doc.rel), decoded));

  if (targetRel.toLowerCase().endsWith('.md')) {
    const target = byRel.get(targetRel) ?? byRelLower.get(targetRel.toLowerCase());
    if (!target) {
      warnings.push(`${doc.rel} links to missing document ${decoded}`);
      return null;
    }
    backlinks.get(target.rel)?.add(doc.rel);
    return { href: `/${target.url}${hash}`, external: false };
  }

  if (assetFiles.has(targetRel)) {
    return { href: `/${targetRel}${hash}`, external: false };
  }

  warnings.push(`${doc.rel} links to missing file ${decoded}`);
  return null;
}

function renderDocument(doc) {
  let html = marked.parse(doc.markdown);

  const seen = new Map();
  html = html.replace(/<h([1-6])([^>]*)>([\s\S]*?)<\/h\1>/g, (match, level, attrs, inner) => {
    const text = decodeEntities(inner.replace(/<[^>]+>/g, '')).trim();
    const base = slugify(text) || `section-${seen.size + 1}`;
    const count = seen.get(base) ?? 0;
    seen.set(base, count + 1);
    const id = count === 0 ? base : `${base}-${count}`;
    if (Number(level) > 1 && Number(level) <= 3) {
      doc.headings.push({ level: Number(level), id, text });
    }
    return `<h${level}${attrs} id="${escapeHtml(id)}"><a class="anchor" href="#${escapeHtml(id)}" aria-hidden="true" tabindex="-1">#</a>${inner}</h${level}>`;
  });

  html = html.replace(/\b(href|src)="([^"]*)"/g, (match, attr, value) => {
    const resolved = resolveLink(value, doc);
    if (!resolved) return match;
    const external = attr === 'href' && resolved.external ? ' target="_blank" rel="noopener noreferrer"' : '';
    return `${attr}="${escapeHtml(resolved.href)}"${external}`;
  });

  html = html.replace(/<pre><code( class="language-([^"]*)")?>([\s\S]*?)<\/code><\/pre>/g, (match, classAttr, language, code) => {
    const label = (language || 'code').toUpperCase();
    return `<div class="code-block">
  <div class="code-head"><span>${escapeHtml(label)}</span><button class="copy-button" type="button" data-copy>Copy</button></div>
  <pre><code${classAttr ?? ''}>${code}</code></pre>
</div>`;
  });

  doc.html = html;
}

for (const doc of docs) renderDocument(doc);

/* ---------------------------------------------------------------- groups */

const platformReadme = byRel.get('specs/platform-monorepo/README.md');
const platformOrder = ['specs/platform-monorepo/README.md'];
if (platformReadme) {
  for (const match of platformReadme.markdown.matchAll(/\]\(([^)#]+\.md)\)/g)) {
    platformOrder.push(path.posix.normalize(path.posix.join('specs/platform-monorepo', match[1])));
  }
}
const platformRank = new Map(platformOrder.map((rel, index) => [rel, index]));

function groupRank(key) {
  if (key === 'platform-monorepo') return 0;
  if (key === 'project') return 2;
  return 1;
}

const groups = [...new Set(docs.map((doc) => doc.groupKey))]
  .sort((a, b) => groupRank(a) - groupRank(b) || a.localeCompare(b))
  .map((key) => {
    const items = docs.filter((doc) => doc.groupKey === key);
    if (key === 'platform-monorepo') {
      items.sort((a, b) => (platformRank.get(a.rel) ?? 999) - (platformRank.get(b.rel) ?? 999) || a.title.localeCompare(b.title));
    } else {
      items.sort((a, b) => {
        const rank = (doc) => {
          const index = FILE_ORDER.indexOf(path.posix.basename(doc.rel).toUpperCase());
          return index === -1 ? FILE_ORDER.length : index;
        };
        return rank(a) - rank(b) || a.title.localeCompare(b.title);
      });
    }
    return { key, label: groupLabel(key), docs: items };
  });

const ordered = groups.flatMap((group) => group.docs);
const previousOf = new Map();
const nextOf = new Map();
ordered.forEach((doc, index) => {
  if (index > 0) previousOf.set(doc.rel, ordered[index - 1]);
  if (index < ordered.length - 1) nextOf.set(doc.rel, ordered[index + 1]);
});

/* ----------------------------------------------------------------- views */

const ICONS = {
  menu: '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M4 7h16M4 12h16M4 17h16"/></svg>',
  search: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="11" cy="11" r="6.5"/><path d="m16 16 4.5 4.5"/></svg>',
  sun: '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>',
  moon: '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z"/></svg>',
  mark: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round"><path d="M12 3 3.5 7.5v9L12 21l8.5-4.5v-9L12 3Z"/><path d="M12 12 3.5 7.5M12 12l8.5-4.5M12 12v9"/></svg>',
};

function sidebarView(current) {
  const sections = groups
    .map((group) => {
      const items = group.docs
        .map((doc) => {
          const active = doc.rel === current.rel;
          return `<li><a href="/${doc.url}"${active ? ' aria-current="page"' : ''}>${escapeHtml(navTitle(doc))}</a></li>`;
        })
        .join('');
      return `<details class="nav-group" open>
  <summary><span>${escapeHtml(group.label)}</span><span class="nav-count">${group.docs.length}</span></summary>
  <ul>${items}</ul>
</details>`;
    })
    .join('\n');

  return `<aside class="sidebar" id="sidebar">
  <div class="sidebar-inner">
    <p class="sidebar-label">Documentation</p>
    ${sections}
  </div>
</aside>`;
}

function railView(doc) {
  const toc = doc.headings
    .filter((heading) => heading.level <= 3)
    .map((heading) => `<li class="toc-level-${heading.level}"><a href="#${escapeHtml(heading.id)}">${escapeHtml(heading.text)}</a></li>`)
    .join('');

  const sources = [...(backlinks.get(doc.rel) ?? [])]
    .map((rel) => byRel.get(rel))
    .filter(Boolean)
    .sort((a, b) => navTitle(a).localeCompare(navTitle(b)));
  const linked = sources.length
    ? `<ul class="backlinks">${sources
        .map((source) => `<li><a href="/${source.url}">${escapeHtml(navTitle(source))}</a><span>${escapeHtml(groupLabel(source.groupKey))}</span></li>`)
        .join('')}</ul>`
    : '<p class="rail-empty">No other document links here yet.</p>';

  return `<aside class="rail">
  ${toc ? `<div class="rail-block"><p class="rail-label">On this page</p><ul class="toc">${toc}</ul></div>` : ''}
  <div class="rail-block"><p class="rail-label">Backlinks</p>${linked}</div>
</aside>`;
}

function pagerView(doc) {
  const previous = previousOf.get(doc.rel);
  const next = nextOf.get(doc.rel);
  if (!previous && !next) return '';
  const link = (target, direction) =>
    target
      ? `<a class="pager-link ${direction}" href="/${target.url}"><span>${direction === 'prev' ? 'Previous' : 'Next'}</span><strong>${escapeHtml(navTitle(target))}</strong></a>`
      : '<span></span>';
  return `<nav class="pager" aria-label="Document navigation">${link(previous, 'prev')}${link(next, 'next')}</nav>`;
}

function searchDialog() {
  return `<div class="search-modal" id="search-modal" hidden>
  <div class="search-backdrop" data-search-close></div>
  <div class="search-panel" role="dialog" aria-modal="true" aria-label="Search documentation">
    <div class="search-field">
      ${ICONS.search}
      <input id="search-input" type="search" placeholder="Search titles, headings, and text" autocomplete="off" spellcheck="false" aria-label="Search documentation">
      <kbd>esc</kbd>
    </div>
    <ul class="search-results" id="search-results"></ul>
    <div class="search-hint"><span>↑↓ to move</span><span>↵ to open</span><span>esc to close</span></div>
  </div>
</div>`;
}

function layout({ title, description, content, rail = '', current = null, home = false }) {
  const themeScript =
    "try{var s=localStorage.getItem('theme');if(!s)s=matchMedia('(prefers-color-scheme: light)').matches?'light':'dark';document.documentElement.dataset.theme=s}catch(e){}";
  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escapeHtml(title)}</title>
${description ? `<meta name="description" content="${escapeHtml(description)}">` : ''}
<meta name="color-scheme" content="dark light">
<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/assets/styles.css">
<script>${themeScript}</script>
</head>
<body${home ? ' class="home"' : ''}>
<header class="topbar">
  <button class="icon-button menu-toggle" id="menu-toggle" aria-label="Toggle navigation" aria-expanded="false">${ICONS.menu}</button>
  <a class="brand" href="/index.html"><span class="brand-mark">${ICONS.mark}</span><span class="brand-text">crawler<em>docs</em></span></a>
  <button class="search-trigger" id="search-open" aria-label="Search documentation">${ICONS.search}<span>Search</span><kbd>/</kbd></button>
  <button class="icon-button theme-toggle" id="theme-toggle" aria-label="Toggle color theme"></button>
</header>
<div class="layout${home ? ' no-rail' : ''}">
  ${current ? sidebarView(current) : ''}
  <div class="nav-scrim" data-nav-close></div>
  <main class="main">
    ${content}
  </main>
  ${rail}
</div>
${searchDialog()}
<script src="/assets/client.js" defer></script>
</body>
</html>`;
}

function docPage(doc) {
  const breadcrumb = `<nav class="breadcrumb" aria-label="Breadcrumb">
  <a href="/index.html">Docs</a><span aria-hidden="true">/</span><span>${escapeHtml(groupLabel(doc.groupKey))}</span><span aria-hidden="true">/</span><span aria-current="page">${escapeHtml(doc.title)}</span>
</nav>`;

  const meta = `<div class="doc-meta">
  <span>${escapeHtml(groupLabel(doc.groupKey))}</span>
  <span>${doc.minutes} min read</span>
  <span><code>${escapeHtml(doc.rel)}</code></span>
</div>`;
  const article = doc.html.replace('</h1>', `</h1>${meta}`);

  return layout({
    title: `${doc.title} · ${SITE_NAME}`,
    description: doc.summary,
    current: doc,
    rail: railView(doc),
    content: `${breadcrumb}
<article class="prose">
${article}
</article>
${pagerView(doc)}
<footer class="page-footer">Source: <code>${escapeHtml(doc.rel)}</code></footer>`,
  });
}

function homePage() {
  const buildDate = new Date().toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
  const quickLinks = START_HERE.map((rel) => byRel.get(rel))
    .filter(Boolean)
    .map(
      (doc, index) => `<a class="quick-link" href="/${doc.url}">
  <span class="quick-index">${String(index + 1).padStart(2, '0')}</span>
  <strong>${escapeHtml(navTitle(doc))}</strong>
  <p>${escapeHtml(doc.summary)}</p>
</a>`,
    )
    .join('\n');

  const cards = groups
    .map((group) => {
      const first = group.docs[0];
      const summary = GROUP_SUMMARIES[group.key] ?? first.summary;
      return `<a class="card" href="/${first.url}">
  <span class="card-kicker">${group.docs.length} ${group.docs.length === 1 ? 'document' : 'documents'}</span>
  <h2>${escapeHtml(group.label)}</h2>
  <p>${escapeHtml(summary || 'Browse this collection.')}</p>
  <span class="card-link">Open collection <span aria-hidden="true">→</span></span>
</a>`;
    })
    .join('\n');

  const indexRows = groups
    .map(
      (group) => `<tr class="index-group"><th colspan="2">${escapeHtml(group.label)}</th></tr>
${group.docs
  .map(
    (doc) =>
      `<tr><td><a href="/${doc.url}">${escapeHtml(navTitle(doc))}</a><span class="index-path">${escapeHtml(doc.rel)}</span></td><td>${escapeHtml(doc.summary)}</td></tr>`,
  )
  .join('\n')}`,
    )
    .join('\n');

  const start = byRel.get('specs/platform-monorepo/README.md') ?? groups[0]?.docs[0];

  return layout({
    title: `${SITE_NAME} · architecture, contracts, and delivery`,
    description: 'Architecture, contracts, state models, and the delivery plan for the crawler platform.',
    home: true,
    content: `<section class="hero">
  <p class="eyebrow">Engineering documentation</p>
  <h1>Everything that ships, written down first.</h1>
  <p class="lede">Architecture, contracts, state models, and the delivery plan for the public job catalog, the admin platform, and managed Windows runners.</p>
  <div class="hero-actions">
    ${start ? `<a class="button primary" href="/${start.url}">Start with the platform spec</a>` : ''}
    <a class="button" href="#all-documents">Browse all documents</a>
  </div>
  <dl class="stats">
    <div><dt>Documents</dt><dd>${docs.length}</dd></div>
    <div><dt>Collections</dt><dd>${groups.length}</dd></div>
    <div><dt>Built</dt><dd>${buildDate}</dd></div>
  </dl>
</section>
<section class="start-here" aria-labelledby="start-here-heading">
  <div class="section-heading"><h2 id="start-here-heading">Start here</h2><p>The four documents that define the platform.</p></div>
  <div class="quick-links">${quickLinks}</div>
</section>
<section class="collections" aria-labelledby="collections-heading">
  <div class="section-heading"><h2 id="collections-heading">Collections</h2><p>Specifications grouped by the work they describe.</p></div>
  <div class="cards">${cards}</div>
</section>
<section class="all-documents" id="all-documents" aria-labelledby="all-documents-heading">
  <div class="section-heading"><h2 id="all-documents-heading">All documents</h2><p>${docs.length} Markdown sources rendered as static pages.</p></div>
  <div class="index-table-wrap">
    <table class="index-table"><tbody>${indexRows}</tbody></table>
  </div>
</section>`,
  });
}

/* ----------------------------------------------------------------- write */

await rm(distDir, { recursive: true, force: true });
await mkdir(path.join(distDir, 'assets'), { recursive: true });

for (const name of ['styles.css', 'client.js', 'favicon.svg']) {
  await copyFile(path.join(siteDir, 'src', name), path.join(distDir, 'assets', name));
}

for (const doc of docs) {
  const target = path.join(distDir, doc.url);
  await mkdir(path.dirname(target), { recursive: true });
  await writeFile(target, docPage(doc), 'utf8');
}

await writeFile(path.join(distDir, 'index.html'), homePage(), 'utf8');

await writeFile(
  path.join(distDir, '404.html'),
  layout({
    title: `Page not found · ${SITE_NAME}`,
    description: 'The requested documentation page does not exist.',
    home: true,
    content: `<section class="hero">
  <p class="eyebrow">404</p>
  <h1>That page is not in the docs.</h1>
  <p class="lede">The link may be stale, or the document may have moved. Use search to find what you need.</p>
  <div class="hero-actions"><a class="button primary" href="/index.html">Back to the docs</a></div>
</section>`,
  }),
  'utf8',
);

const searchIndex = docs.map((doc) => ({
  title: doc.title,
  url: `/${doc.url}`,
  group: groupLabel(doc.groupKey),
  headings: doc.headings.map((heading) => heading.text),
  text: plainText(doc.markdown).slice(0, 4000),
}));
await writeFile(path.join(distDir, 'search-index.json'), JSON.stringify(searchIndex), 'utf8');

for (const rel of assetFiles) {
  const target = path.join(distDir, rel);
  await mkdir(path.dirname(target), { recursive: true });
  await copyFile(path.join(repoRoot, rel), target);
}

await writeFile(
  path.join(distDir, '_headers'),
  `/assets/*
  Cache-Control: public, max-age=31536000, immutable

/search-index.json
  Cache-Control: public, max-age=0, must-revalidate
`,
  'utf8',
);

const broken = [...new Set(warnings)];
if (broken.length) {
  console.warn(`\n${broken.length} unresolved link(s):`);
  for (const warning of broken) console.warn(`  - ${warning}`);
}

console.log(`Built ${docs.length} documents in ${groups.length} collections → ${path.relative(repoRoot, distDir)}`);
