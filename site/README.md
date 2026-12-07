# Crawler docs site

A small static site generator for the Markdown specifications in `../specs` and
the root project documents (`README.md`, `DESIGN.md`, `GLOSSARY.md`).

Every build produces:

- one static HTML page per document
- a grouped sidebar with previous/next navigation
- a per-page table of contents and backlinks
- client-side search over titles, headings, and body text
- copied contracts and model artifacts so document links resolve

There is no runtime service. The output is plain HTML, CSS, JavaScript, and JSON.

## Local development

```powershell
cd site
npm install
npm run dev
```

`npm run dev` builds the site and serves it at <http://localhost:4173>. While it
runs, changes under `../specs`, `src/`, and `build.mjs` trigger a rebuild.

Build once without serving:

```powershell
npm run build
```

The output is written to `site/dist/`.

## Deploy to Cloudflare Pages

Connect the repository in the Cloudflare Pages dashboard and use:

| Setting | Value |
| --- | --- |
| Framework preset | None |
| Root directory | `site` |
| Build command | `npm run build` |
| Build output directory | `dist` |

Or deploy from the command line:

```powershell
cd site
npm run build
npx wrangler pages deploy dist --project-name crawler-docs
```

`wrangler.toml` already sets `pages_build_output_dir = "./dist"`.

## Adding a document

Add a Markdown file under `../specs/<collection>/`. The next build picks it up,
derives its title from the first `#` heading, and adds it to the sidebar. Links
to other `.md` files are rewritten to their generated pages and become
backlinks.

The platform collection is ordered by the numbered list in
`../specs/platform-monorepo/README.md`. Other collections follow
`README.md`, `PRODUCT.md`, `SPEC.md`, `TECH.md`, `DESIGN.md`,
`CURRENT_STATE.md`, `RESEARCH.md`, then alphabetical order.

## Design references

The layout follows real documentation and developer-tool screens from
[pixlpin](https://pixlpin.com):

- [OpenAI Platform — API docs](https://pixlpin.com/apps/openai-platform)
  for the persistent sidebar, article column, breadcrumb, and the code panel
  with a language label and copy action.
- [Higgsfield — skill detail](https://pixlpin.com/apps/higgsfield)
  for the dark documentation body and restrained single-accent palette.
- [Linear — home](https://pixlpin.com/apps/linear-web)
  for the collection index structure: sidebar, short intro, and linked cards.
- [Lovable — app detail](https://pixlpin.com/apps/lovable-ucht)
  for the compact breadcrumb and title block above long-form content.

