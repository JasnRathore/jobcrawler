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

## Deploy to Cloudflare Workers

The site is an asset-only Worker: Cloudflare serves the files in `dist/` with no
request-time script. `wrangler.toml` sets the assets directory and the custom
404 page.

### Git-connected builds (recommended)

1. Push the repository to GitHub.
2. In the Cloudflare dashboard, go to **Workers & Pages → Create → Workers →
   Import a repository** and select the repo.
3. Use these settings:

| Setting | Value |
| --- | --- |
| Project name | `jobcrawler` |
| Root directory | `site` |
| Build command | `npm run build` |
| Deploy command | `npx wrangler deploy` |
| Preview command | Leave the default |

The root directory matters. The build must run inside `site/`, where
`package.json` and `wrangler.toml` live; the deploy command then finds
`./dist`. The first build deploys to
`https://jobcrawler.<your-subdomain>.workers.dev`. Later pushes to the
production branch redeploy automatically. Add a custom domain under the
Worker's **Settings → Domains & Routes**.

If you choose a different project name, change `name` in `site/wrangler.toml`
to match, and push again.

### Direct deploy

```powershell
cd site
npx wrangler login
npm run deploy
```

`npx wrangler login` is only needed once. `npm run deploy` runs the build and
then `npx wrangler deploy`. The first deploy creates the `jobcrawler` Worker.

### Cloudflare Pages

Pages still works, but Cloudflare recommends Workers for new static sites. If
you use Pages instead, set the build output directory to `dist` and deploy with
`npx wrangler pages deploy dist --project-name <name>`. The generated
`_headers` file works on both platforms.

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

