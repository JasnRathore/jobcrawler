# Crawler docs site

A small static site generator for the Markdown specifications in `../specs` and
the root project documents (`README.md`, `DESIGN.md`, `GLOSSARY.md`).

Every build produces:

- one static HTML page per document
- a single-column index on the home page, grouped by collection
- previous/next navigation and backlinks on each document page
- client-side search over titles, headings, and body text
- copied contracts and model artifacts so document links resolve

There is no runtime service. The output is plain HTML, CSS, JavaScript, JSON,
and one self-hosted variable font.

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
derives its title from the first `#` heading, and adds it to the home index. Links
to other `.md` files are rewritten to their generated pages and become
backlinks.

The platform collection is ordered by the numbered list in
`../specs/platform-monorepo/README.md`. Other collections follow
`README.md`, `PRODUCT.md`, `SPEC.md`, `TECH.md`, `DESIGN.md`,
`CURRENT_STATE.md`, `RESEARCH.md`, then alphabetical order.

## Design direction

The site is a single-column index in the "design engineer minimalist"
style: a 600px reading column, no navbar, sidebar, rail, cards, or shadows.
Hierarchy comes from small type-size changes and gray values rather than
large display type. Document rows are flex rows that expand into a soft
`#F4F4F5` pill on hover, with sibling rows dimming. Inter is self-hosted
from `src/fonts` so the type renders consistently across platforms.

Reference points:

- [shud.in](https://shud.in/) for the centered column and quiet type scale.
- [ryhan.me](https://ryhan.me/) for the index list rhythm.
- [ja.mt](https://ja.mt/) for the tiny gray section labels.
- [deeplakhani.co](https://deeplakhani.co/) for the row hover treatment.
- [marco.fyi](https://www.marco.fyi/) for restrained metadata.
- [benji.org](https://benji.org/) for long-form reading with no chrome.

