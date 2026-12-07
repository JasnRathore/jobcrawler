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
    hasDiagrams: false,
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

  html = html.replace(/<pre><code class="language-mermaid">([\s\S]*?)<\/code><\/pre>/g, (match, source) => {
    doc.hasDiagrams = true;
    return `<figure class="diagram">
  <div class="diagram-scroll"><div class="mermaid">${source}</div></div>
</figure>`;
  });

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

  html = html.replace(/<table>([\s\S]*?)<\/table>/g, '<div class="table-wrap"><table>$1</table></div>');

  html = html.replace(/<pre><code( class="language-([^"]*)")?>([\s\S]*?)<\/code><\/pre>/g, (match, classAttr, language, code) => {
    const label = (language || 'code').toUpperCase();
    return `<div class="code-block">
  <div class="code-head"><span>${escapeHtml(label)}</span><button class="copy-button" type="button" data-copy data-state="idle">
    <span class="copy-icon copy-idle" aria-hidden="true"><svg viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></span>
    <span class="copy-icon copy-done" aria-hidden="true"><svg viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="m5 13 4 4L19 7"/></svg></span>
    <span class="copy-label">Copy</span>
  </button></div>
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

function searchDialog() {
  return `<div class="search-modal" id="search-modal" hidden>
  <div class="search-backdrop" data-search-close></div>
  <div class="search-panel" role="dialog" aria-modal="true" aria-label="Search documentation">
    <div class="search-field">
      <input id="search-input" type="search" placeholder="Search documents" autocomplete="off" spellcheck="false" aria-label="Search documentation">
      <kbd>esc</kbd>
    </div>
    <ul class="search-results" id="search-results"></ul>
    <div class="search-hint"><span>↑↓ move</span><span>↵ open</span><span>esc close</span></div>
  </div>
</div>`;
}

function layout({ title, description, content, hasDiagrams = false }) {
  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escapeHtml(title)}</title>
${description ? `<meta name="description" content="${escapeHtml(description)}">` : ''}
<meta name="color-scheme" content="light">
<meta name="theme-color" content="#fcfcfc">
<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">
<link rel="preload" href="/assets/fonts/InterVariable.woff2" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="/assets/styles.css">
<noscript><style>.mermaid { display: block; width: auto; min-width: 0; opacity: 1; white-space: pre-wrap; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 13px; line-height: 1.65; }</style></noscript>
</head>
<body id="top">
<main class="page">
${content}
</main>
${searchDialog()}
${hasDiagrams ? '<script src="/assets/mermaid.min.js" defer></script>\n' : ''}<script src="/assets/client.js" defer></script>
</body>
</html>`;
}

function docPage(doc) {
  const group = groupLabel(doc.groupKey);
  const meta = `<p class="doc-meta">${doc.minutes} min read</p>`;
  const article = doc.html.replace('</h1>', `</h1>${meta}`);

  const sources = [...(backlinks.get(doc.rel) ?? [])]
    .map((rel) => byRel.get(rel))
    .filter(Boolean)
    .sort((a, b) => navTitle(a).localeCompare(navTitle(b)));
  const backlinksSection = sources.length
    ? `<section class="section">
  <div class="section-head"><h2>Referenced by</h2><span class="section-count">${sources.length} ${sources.length === 1 ? 'link' : 'links'}</span></div>
  <ul class="list">
${sources
  .map(
    (source) =>
      `    <li><a class="row" href="/${source.url}"><span class="row-title">${escapeHtml(navTitle(source))}</span><span class="row-meta">${escapeHtml(groupLabel(source.groupKey))}</span></a></li>`,
  )
  .join('\n')}
  </ul>
</section>`
    : '';

  const previous = previousOf.get(doc.rel);
  const next = nextOf.get(doc.rel);
  const pager =
    previous || next
      ? `<nav class="foot-nav" aria-label="Document navigation">
${previous ? `  <a class="row" href="/${previous.url}"><span class="row-title">${escapeHtml(navTitle(previous))}</span><span class="row-meta">← Previous</span></a>` : ''}
${next ? `  <a class="row" href="/${next.url}"><span class="row-title">${escapeHtml(navTitle(next))}</span><span class="row-meta">Next →</span></a>` : ''}
</nav>`
      : '';

  return layout({
    title: `${doc.title} · ${SITE_NAME}`,
    description: doc.summary,
    hasDiagrams: doc.hasDiagrams,
    content: `<nav class="crumb" aria-label="Breadcrumb"><a href="/index.html">Docs</a><span aria-hidden="true">/</span><a href="/index.html#${escapeHtml(doc.groupKey)}">${escapeHtml(group)}</a></nav>
<article class="prose">
${article}
</article>
${backlinksSection}
${pager}
<footer class="footer"><a href="/index.html">All documents</a><span aria-hidden="true">·</span><button class="link-button" type="button" data-search-open>Search</button><span aria-hidden="true">·</span><a href="#top">Top</a></footer>`,
  });
}

function homePage() {
  const sections = groups
    .map(
      (group) => `<section class="section" id="${escapeHtml(group.key)}">
  <div class="section-head"><h2>${escapeHtml(group.label)}</h2><span class="section-count">${group.docs.length} ${group.docs.length === 1 ? 'doc' : 'docs'}</span></div>
  <ul class="list">
${group.docs
  .map(
    (doc) =>
      `    <li><a class="row" href="/${doc.url}"><span class="row-title">${escapeHtml(navTitle(doc))}</span><span class="row-meta">${doc.minutes} min</span></a></li>`,
  )
  .join('\n')}
  </ul>
</section>`,
    )
    .join('\n');

  return layout({
    title: `${SITE_NAME} · architecture, contracts, and delivery`,
    description: 'Specifications for a public job catalog, a privileged admin platform, and managed Windows runners.',
    content: `<header class="intro">
  <h1>Crawler <span class="h1-muted">docs</span></h1>
  <p class="bio">Specifications for a public job catalog, a privileged admin platform, and managed Windows runners. They define the architecture, contracts, data and state models, operations, and delivery sequence. Everything here is the source of truth for implementation.</p>
</header>
${sections}
<section class="section">
  <h2>Elsewhere</h2>
  <p class="inline-links"><button class="link-button" type="button" data-search-open>Search</button><span aria-hidden="true">·</span><a href="#top">Back to top</a></p>
</section>`,
  });
}

/* ----------------------------------------------------------------- write */

await rm(distDir, { recursive: true, force: true });
await mkdir(path.join(distDir, 'assets'), { recursive: true });

for (const name of ['styles.css', 'client.js', 'favicon.svg']) {
  await copyFile(path.join(siteDir, 'src', name), path.join(distDir, 'assets', name));
}
await mkdir(path.join(distDir, 'assets', 'fonts'), { recursive: true });
await copyFile(
  path.join(siteDir, 'src', 'fonts', 'InterVariable.woff2'),
  path.join(distDir, 'assets', 'fonts', 'InterVariable.woff2'),
);
if (docs.some((doc) => doc.hasDiagrams)) {
  await copyFile(
    path.join(siteDir, 'node_modules', 'mermaid', 'dist', 'mermaid.min.js'),
    path.join(distDir, 'assets', 'mermaid.min.js'),
  );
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
    content: `<section class="intro">
  <p class="eyebrow">404</p>
  <h1>That page is not in the docs.</h1>
  <p class="bio">The link may be stale, or the document may have moved. Search the index to find what you need.</p>
</section>
<section class="section">
  <h2>Elsewhere</h2>
  <p class="inline-links"><a href="/index.html">All documents</a><span aria-hidden="true">·</span><button class="link-button" type="button" data-search-open>Search</button></p>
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
