/* Client behaviour for the static docs site: theme, mobile nav, search, TOC. */

const html = document.documentElement;

/* ------------------------------------------------------------------ theme */

const themeToggle = document.getElementById('theme-toggle');
if (themeToggle) {
  const sun =
    '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>';
  const moon =
    '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z"/></svg>';
  themeToggle.innerHTML = `<span class="icon-sun">${sun}</span><span class="icon-moon">${moon}</span>`;
  themeToggle.addEventListener('click', () => {
    const next = html.dataset.theme === 'light' ? 'dark' : 'light';
    html.dataset.theme = next;
    try {
      localStorage.setItem('theme', next);
    } catch {
      /* storage can be unavailable */
    }
  });
}

/* -------------------------------------------------------------- mobile nav */

const menuToggle = document.getElementById('menu-toggle');
const navScrim = document.querySelector('.nav-scrim');

function setNav(open) {
  document.body.classList.toggle('nav-open', open);
  menuToggle?.setAttribute('aria-expanded', String(open));
}

menuToggle?.addEventListener('click', () => setNav(!document.body.classList.contains('nav-open')));
navScrim?.addEventListener('click', () => setNav(false));
document.querySelectorAll('.sidebar a').forEach((link) => link.addEventListener('click', () => setNav(false)));

/* ----------------------------------------------------------------- search */

const searchModal = document.getElementById('search-modal');
const searchInput = document.getElementById('search-input');
const searchResults = document.getElementById('search-results');

let searchIndex = null;
let matches = [];
let activeIndex = -1;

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

function openSearch() {
  searchModal.hidden = false;
  document.body.classList.add('search-open');
  searchInput.value = '';
  searchInput.focus();
  ensureIndex().then(() => renderResults(''));
}

function closeSearch() {
  searchModal.hidden = true;
  document.body.classList.remove('search-open');
}

document.getElementById('search-open')?.addEventListener('click', openSearch);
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

  if (event.key === 'Escape') {
    if (!searchModal?.hidden) closeSearch();
    setNav(false);
    return;
  }

  if ((event.key === '/' && !typing) || ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k')) {
    event.preventDefault();
    if (searchModal?.hidden) openSearch();
  }
});

/* --------------------------------------------------------------- copy code */

document.querySelectorAll('.prose pre').forEach((pre) => {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'copy-button';
  button.textContent = 'Copy';
  button.addEventListener('click', async () => {
    const text = pre.querySelector('code')?.innerText ?? pre.innerText;
    try {
      await navigator.clipboard.writeText(text);
      button.textContent = 'Copied';
      setTimeout(() => {
        button.textContent = 'Copy';
      }, 1400);
    } catch {
      button.textContent = 'Failed';
      setTimeout(() => {
        button.textContent = 'Copy';
      }, 1400);
    }
  });
  pre.append(button);
});

/* ------------------------------------------------------------- table of contents */

const tocLinks = [...document.querySelectorAll('.toc a')];
if (tocLinks.length) {
  const byId = new Map(tocLinks.map((link) => [decodeURIComponent(link.hash.slice(1)), link]));
  const headings = [...document.querySelectorAll('.prose h2[id], .prose h3[id]')];
  let queued = false;

  const updateToc = () => {
    queued = false;
    const offset = 130;
    let current = headings[0];
    for (const heading of headings) {
      if (heading.getBoundingClientRect().top <= offset) current = heading;
      else break;
    }
    tocLinks.forEach((link) => link.classList.remove('active'));
    if (current) byId.get(current.id)?.classList.add('active');
  };

  window.addEventListener(
    'scroll',
    () => {
      if (queued) return;
      queued = true;
      requestAnimationFrame(updateToc);
    },
    { passive: true },
  );
  updateToc();
}

/* Keep the active sidebar entry visible without moving the page. */
document.querySelector('.nav-group a[aria-current="page"]')?.scrollIntoView({ block: 'center' });
