# Crawler docs site

A small static site generator for the Markdown specifications in `../specs` and
the root project documents (`README.md`, `DESIGN.md`, `GLOSSARY.md`).

Every build produces:

- one static HTML page per document
- a single-column index on the home page, grouped by collection
- previous/next navigation and backlinks on each document page
- client-side search over titles, headings, and body text
- rendered Mermaid diagrams on pages that contain a `mermaid` code fence
- copied contracts and model artifacts so document links resolve

There is no runtime service. The output is plain HTML, CSS, JavaScript, JSON,
and one self-hosted variable font. Diagram pages also load a self-hosted Mermaid
bundle; pages without diagrams never download it.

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

### Git integration (recommended)

In the Cloudflare dashboard, open **Workers & Pages → Create → Pages →
Connect to Git**, select the repository, and use:

| Setting | Value |
| --- | --- |
| Framework preset | None |
| Root directory | `site` |
| Build command | `npm run build` |
| Build output directory | `dist` |

The first push to the production branch deploys the site. Later pushes
redeploy automatically, and other branches get preview deployments.

### Direct upload

```powershell
cd site
npx wrangler login
npm run deploy
```

`npx wrangler login` is only needed once. `npm run deploy` builds the site and
uploads `dist/` with `npx wrangler pages deploy dist --project-name crawler-docs`.
The first deploy asks to create the `crawler-docs` project; accept it.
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

## Diagrams

Wrap Mermaid source in a code fence tagged `mermaid`. The build converts it to
a diagram container and the client renders it after the page loads, using the
site's type and gray palette. Diagrams break out to 860px on desktop and scroll
horizontally on narrow screens. If rendering fails, the original source is shown
instead.

## Design direction

The site is a single-column index in the "design engineer minimalist"
style: a 600px reading column, no navbar, sidebar, rail, cards, or shadows.
Hierarchy comes from small type-size changes and gray values rather than
large display type. Document rows are flex rows that expand into a soft
`#F4F4F5` pill on hover. Inter is self-hosted
from `src/fonts` so the type renders consistently across platforms.

Reference points:

- [shud.in](https://shud.in/) for the centered column and quiet type scale.
- [ryhan.me](https://ryhan.me/) for the index list rhythm.
- [ja.mt](https://ja.mt/) for the tiny gray section labels.
- [deeplakhani.co](https://deeplakhani.co/) for the row hover treatment.
- [marco.fyi](https://www.marco.fyi/) for restrained metadata.
- [benji.org](https://benji.org/) for long-form reading with no chrome.

