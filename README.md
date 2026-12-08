# digitalgarden-backend

A public markdown publishing platform: users log in, publish an Obsidian
note (with plugin content like Excalidraw-style drawings, TikZ diagrams,
math, and SVGs), and a homepage shows a feed of notes published by
everyone. This repo is the Go backend; the Next.js frontend lives in the
sibling repo [`digitalgarden-frontend`](../digitalgarden-frontend).

## Core design decision

Unlike most stacks (where markdown parsing lives in the JS ecosystem via
remark/rehype), **Go owns the markdown parsing here**, using
[goldmark](https://github.com/yuin/goldmark) (the same parser Hugo uses).
The frontend never parses markdown itself — every API response ships an
already-parsed JSON tree that the frontend renders by dispatching on each
node's `type`. Go's job stops at extracting structured data and tagging a
node's type; turning certain plugin content into pixels (Excalidraw,
TikZ, Mermaid) is unavoidably a browser job, since those renderers are
JS/WASM libraries with no Go equivalent.

## Supported markdown & plugin syntax

- Headings, paragraphs, lists (ordered/unordered), bold, italic, inline
  code, links (including bare autolinks)
- Inline (`$...$`) and block (`$$...$$`) math
- Images: Obsidian embeds (`![[x.png]]`, `![[x.png|300]]`, resolved by
  file name like Obsidian does) and standard `![alt](x.png)`; local files
  resolve to their uploaded Supabase Storage URL at publish time,
  `http(s)` images are kept as-is. Other `[[wikilinks]]` and non-image
  embeds aren't supported yet and stay as their original text
- Fenced code blocks, tagged with their language
- **TikZ** diagrams (` ```tikz `): Go extracts the raw source; the
  frontend compiles it client-side via a WASM LaTeX engine
  ([tikzjax](https://github.com/kisonecat/tikzjax)) — chosen over
  server-side compilation for security (no LaTeX toolchain running on the
  backend)
- **SVG** blocks (` ```svg `, from Obsidian's SVG Editor plugin): passed
  through as-is, ready to drop into the DOM
- **WaveDrom** timing diagrams (` ```wavedrom `): the source is WaveJSON
  (a JS object literal, not JSON), so Go normalizes it to strict JSON
  and the frontend only ever needs `JSON.parse` — never `eval`, which is
  how WaveDrom's own browser loader reads it. A block that doesn't
  normalize falls back to a plain code block
- Obsidian's **CircuiTikZ Designer** plugin blocks: a preprocessing pass
  unwraps its JSON payload into a plain SVG block before parsing, so it's
  indistinguishable from a native SVG block downstream

A general preprocessing pipeline (`internal/markdown/preprocess.go`) runs
before goldmark parses, for working around real parser quirks and
normalizing plugin-specific formats — see its doc comments for the
specific bugs/formats it handles.

## Features

- Google OAuth login, backend-issued JWT sessions
- Publish a note (title + markdown, optional slug/excerpt/tags), with the
  local images it embeds: each image is uploaded first
  (`POST /api/attachments`), then the publish request lists which upload
  each embedded file name resolves to. A note embedding an image that
  wasn't supplied is rejected with the missing file names, never
  published with a broken image
- A command-line publish script (`cmd/publish`) that does the whole
  image dance for a note in an Obsidian vault — see below
- Public feed (`GET /api/notes`) and single-note read (`GET
  /api/notes/:slug`), plus a raw-markdown download endpoint
- Edit and delete your own notes (author-gated; a straight update/delete,
  no version history)
- Keyword search across title, author, excerpt, and body
  (`GET /api/notes/search?q=`), returning **where** each result matched
  (highlighted snippets), not just that it matched

## Architecture

Layered like the sibling learning project `onlineshopping-backend`:
domain (pure business objects + sentinel errors) → infra (Postgres,
OpenSearch, Google/JWT auth — implements interfaces implicitly) → service
(defines the repository/port interfaces it needs) → handler (Gin HTTP
adapters). See `CLAUDE.md` for the full set of conventions this repo
follows.

## Deployment — fully on free tiers

| Piece | Where | Notes |
|---|---|---|
| Backend (this repo) | [Vercel](https://vercel.com) | Go serverless runtime, reads `PORT` dynamically |
| Frontend | [Vercel](https://vercel.com) | Next.js, sibling repo |
| Database | [Supabase](https://supabase.com) Postgres | Shared instance with `onlineshopping-backend`, isolated via its own `digitalgarden` schema |
| Search index | [Bonsai](https://bonsai.io) (OpenSearch/Elasticsearch) | Shared cluster with `onlineshopping-backend`, isolated via its own `note` index |
| Auth | Google OAuth + self-issued JWT (HS256) | No paid identity provider; shares one Google Cloud OAuth Client with `onlineshopping-backend`, independent JWT secret |

Nothing in this stack requires a paid tier at the project's current scale.

## API

| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/api/auth/google` | — | Exchange a Google ID token for a session JWT |
| GET | `/api/notes` | — | Public feed (`?limit=`) |
| GET | `/api/notes/search` | — | Keyword search (`?q=`, `?limit=`) with matched snippets |
| GET | `/api/notes/:slug` | — | Single note, full parsed tree |
| GET | `/api/notes/:slug/download` | — | Raw markdown source as a file |
| POST | `/api/notes` | required | Publish a note; `attachments: [{filename, sha256}]` must cover every local image it embeds (else 400 with `missing`) |
| PUT | `/api/notes/:slug` | required, author-only | Edit a note; images not re-sent in `attachments` keep what they resolved to before |
| DELETE | `/api/notes/:slug` | required, author-only | Delete a note |
| POST | `/api/attachments` | required | Upload one image (multipart field `file`, png/jpeg/gif/webp, ≤4MB) to Supabase Storage; returns its `sha256` and public `url` |
| GET | `/api/auth/me` | required | The token's `user_id` (lets the frontend check who is asking to refresh a cached page) |

## Local development

```sh
cp .env.example .env.local   # fill in real values
go run .
```

Required environment variables are documented in `.env.example`:
Postgres connection string, Google OAuth client ID, JWT secret, and Bonsai
cluster credentials.

```sh
go build ./...
go vet ./...
go test ./...
```

## Publishing a note with images: `cmd/publish`

The website's upload form sends only the markdown, so it can't publish a
note that embeds local images (the browser can't see the vault around the
file). The publish script can:

```sh
go run ./cmd/publish [-title T] [-slug S] [-excerpt E] [-dry-run] path/to/Note.md
```

It finds every image the note embeds (`![[x.png]]`, `![[x.png|300]]`,
`![alt](x.png)`), looks each one up anywhere in the vault (the folder
holding `.obsidian`; a name found twice must have a copy next to the note,
otherwise it stops rather than guess), uploads them one per request, then
publishes — or updates, keeping the note's tags, if you already published
that slug — and finally asks the frontend to drop its cached copy of the
page. Title defaults to the file name, slug to the title slugified.

Auth: the token is the backend JWT the website holds once you're signed
in — copy `backendToken` from `<site>/api/auth/session` into
`GARDEN_TOKEN` or `~/.config/garden/token` (it expires after 7 days).
`GARDEN_API` / `GARDEN_SITE` (or `-api` / `-site`) point it at a local
backend/frontend instead of production.

The page refresh needs a matching frontend route
(`POST <site>/api/notes/:slug/revalidate`); if it fails the note is still
published, and the author's Refresh button on the page does the same.
