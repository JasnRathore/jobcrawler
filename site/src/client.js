/* Client behaviour for the static docs site: search and copy. */

const searchModal = document.getElementById('search-modal');
const searchInput = document.getElementById('search-input');
const searchResults = document.getElementById('search-results');

let searchIndex = null;
let matches = [];
let activeIndex = -1;
let lastFocused = null;

const escapeHtml = (value) =>
  value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

const escapeRegExp = (value) => value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function highlight(text, needle) {
  const safe = escapeHtml(text);
  if (!needle) return safe;
  return safe.replace(new RegExp(`(${escapeRegExp(needle)})`, 'ig'), '<mark>$1</mark>');
}

async function ensureIndex() {
  if (!searchIndex) {
    const response = await fetch('/search-index.json');
    searchIndex = await response.json();
  }
  return searchIndex;
}

function findMatches(query) {
  const needle = query.trim().toLowerCase();
  if (!searchIndex) return [];
  if (!needle) {
    return searchIndex.slice(0, 8).map((entry) => ({ entry, snippet: entry.text.slice(0, 110), score: 3 }));
  }

  const found = [];
  for (const entry of searchIndex) {
    const inTitle = entry.title.toLowerCase().includes(needle);
    const heading = entry.headings.find((value) => value.toLowerCase().includes(needle));
    const textIndex = entry.text.toLowerCase().indexOf(needle);
    if (!inTitle && !heading && textIndex === -1) continue;

    let snippet = '';
    if (textIndex !== -1) {
      const start = Math.max(0, textIndex - 48);
      snippet = `${start > 0 ? '…' : ''}${entry.text.slice(start, start + 130).trim()}…`;
    } else if (heading) {
      snippet = `Section: ${heading}`;
    }
    found.push({ entry, snippet, score: inTitle ? 0 : heading ? 1 : 2 });
  }

  return found.sort((a, b) => a.score - b.score).slice(0, 12);
}

function renderResults(query) {
  matches = findMatches(query);
  activeIndex = matches.length ? 0 : -1;

  if (!matches.length) {
    searchResults.innerHTML = `<li class="search-empty">No matches for “${escapeHtml(query)}”.</li>`;
    return;
  }

  searchResults.innerHTML = matches
    .map(
      (match, index) => `<li><a href="${escapeHtml(match.entry.url)}" data-index="${index}" class="${index === 0 ? 'active' : ''}">
  <span class="result-group">${escapeHtml(match.entry.group)}</span>
  <strong>${highlight(match.entry.title, query)}</strong>
  ${match.snippet ? `<p>${highlight(match.snippet, query)}</p>` : ''}
</a></li>`,
    )
    .join('');
}

function moveActive(delta) {
  if (!matches.length) return;
  activeIndex = (activeIndex + delta + matches.length) % matches.length;
  const links = [...searchResults.querySelectorAll('a')];
  links.forEach((link, index) => link.classList.toggle('active', index === activeIndex));
  links[activeIndex]?.scrollIntoView({ block: 'nearest' });
}

function openSearch(trigger) {
  if (!searchModal) return;
  lastFocused =
    trigger instanceof HTMLElement
      ? trigger
      : document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
  searchModal.hidden = false;
  document.body.classList.add('search-open');
  searchInput.value = '';
  searchInput.focus();
  ensureIndex().then(() => renderResults(''));
}

function closeSearch() {
  if (!searchModal) return;
  searchModal.hidden = true;
  document.body.classList.remove('search-open');
  lastFocused?.focus({ preventScroll: true });
}

document.querySelectorAll('[data-search-open], #search-open').forEach((element) => {
  element.addEventListener('click', (event) => {
    event.preventDefault();
    openSearch(element);
  });
});
searchModal?.querySelectorAll('[data-search-close]').forEach((element) => element.addEventListener('click', closeSearch));

searchInput?.addEventListener('input', () => renderResults(searchInput.value));

searchInput?.addEventListener('keydown', (event) => {
  if (event.key === 'ArrowDown') {
    event.preventDefault();
    moveActive(1);
  } else if (event.key === 'ArrowUp') {
    event.preventDefault();
    moveActive(-1);
  } else if (event.key === 'Enter') {
    event.preventDefault();
    const target = matches[activeIndex === -1 ? 0 : activeIndex];
    if (target) window.location.href = target.entry.url;
  }
});

searchResults?.addEventListener('mousemove', (event) => {
  const link = event.target.closest('a[data-index]');
  if (!link) return;
  const index = Number(link.dataset.index);
  if (index === activeIndex) return;
  activeIndex = index;
  searchResults.querySelectorAll('a').forEach((item, itemIndex) => item.classList.toggle('active', itemIndex === index));
});

document.addEventListener('keydown', (event) => {
  const target = event.target;
  const typing = target instanceof HTMLElement && (target.matches('input, textarea, select') || target.isContentEditable);

  if (event.key === 'Escape' && !searchModal?.hidden) {
    closeSearch();
    return;
  }

  if ((event.key === '/' && !typing) || ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k')) {
    event.preventDefault();
    if (searchModal?.hidden) openSearch();
  }
});

/* ----------------------------------------------------------------- copy code */

document.addEventListener('click', async (event) => {
  const button = event.target.closest('[data-copy]');
  if (!button) return;
  const block = button.closest('.code-block') ?? button.closest('pre');
  const text = block?.querySelector('code')?.innerText ?? '';
  const label = button.querySelector('.copy-label');
  const reset = () => {
    button.dataset.state = 'idle';
    if (label) label.textContent = 'Copy';
  };
  try {
    await navigator.clipboard.writeText(text);
    button.dataset.state = 'copied';
    if (label) label.textContent = 'Copied';
    setTimeout(reset, 1600);
  } catch {
    button.dataset.state = 'failed';
    if (label) label.textContent = 'Failed';
    setTimeout(reset, 1600);
  }
});

/* --------------------------------------------------------------- diagrams */

const DIAGRAM_THEME = {
  background: '#ffffff',
  fontFamily: 'Inter, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif',
  fontSize: '13px',
  useGradient: false,
  dropShadow: 'none',
  primaryColor: '#f4f4f5',
  primaryTextColor: '#171717',
  primaryBorderColor: '#d4d4d8',
  secondaryColor: '#fafafa',
  secondaryTextColor: '#171717',
  secondaryBorderColor: '#e4e4e7',
  tertiaryColor: '#ffffff',
  tertiaryTextColor: '#171717',
  tertiaryBorderColor: '#e4e4e7',
  mainBkg: '#f4f4f5',
  nodeBorder: '#d4d4d8',
  nodeTextColor: '#171717',
  lineColor: '#a1a1aa',
  textColor: '#171717',
  edgeLabelBackground: '#ffffff',
  clusterBkg: '#fafafa',
  clusterBorder: '#e4e4e7',
  titleColor: '#171717',
  actorBkg: '#f4f4f5',
  actorBorder: '#d4d4d8',
  actorTextColor: '#171717',
  actorLineColor: '#d4d4d8',
  signalColor: '#71717a',
  signalTextColor: '#171717',
  labelBoxBkgColor: '#f4f4f5',
  labelBoxBorderColor: '#d4d4d8',
  labelTextColor: '#171717',
  loopTextColor: '#52525b',
  noteBkgColor: '#fafafa',
  noteBorderColor: '#e4e4e7',
  noteTextColor: '#52525b',
  activationBkgColor: '#e4e4e7',
  activationBorderColor: '#a1a1aa',
  sequenceNumberColor: '#ffffff',
};

function showDiagramSource(figure, source) {
  const node = figure.querySelector('.mermaid');
  if (!node) return;
  const pre = document.createElement('pre');
  pre.className = 'diagram-source';
  pre.textContent = source ?? node.textContent;
  node.replaceChildren(pre);
  figure.classList.add('is-error');
}

async function renderDiagrams() {
  const figures = [...document.querySelectorAll('.diagram')];
  if (!figures.length) return;

  if (!window.mermaid) {
    figures.forEach((figure) => showDiagramSource(figure));
    return;
  }

  const mermaid = window.mermaid;
  mermaid.initialize({
    startOnLoad: false,
    suppressErrorRendering: true,
    theme: 'base',
    themeVariables: DIAGRAM_THEME,
    fontSize: 13,
    flowchart: { useMaxWidth: false, htmlLabels: true, curve: 'basis', padding: 10, nodeSpacing: 30, rankSpacing: 44 },
    sequence: { useMaxWidth: false, diagramMarginX: 12, diagramMarginY: 12, actorMargin: 42, boxMargin: 8 },
    state: { useMaxWidth: false },
  });

  try {
    await document.fonts.ready;
  } catch {
    /* render with the fallback font */
  }

  for (const figure of figures) {
    const node = figure.querySelector('.mermaid');
    if (!node) continue;
    const source = node.textContent;
    try {
      await mermaid.run({ nodes: [node] });
      figure.classList.add('is-rendered');
    } catch (error) {
      showDiagramSource(figure, source);
      console.error('Could not render diagram', error);
    }
  }
}

renderDiagrams();

