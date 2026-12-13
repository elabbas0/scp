# SCP Foundation archive

A fast, small wiki for the SCP Foundation. It's one Go binary and one SQLite file. Pages are rendered once, when they are saved. A page view is a single indexed read, a string pass that strips the sections the reader isn't cleared for, and gzip. There are no frameworks and no web fonts. The whole interface is one stylesheet and one script, 10 KB together once gzipped, and every page works with JavaScript turned off.

## Quick start

```bash
go build -o scpwiki ./cmd/scpwiki
./scpwiki import            # migrate the SCP Wiki: items, tales, GoI formats, hubs
./scpwiki serve             # http://localhost:8080
```

The first account you register is seated on the O5 Council (Level 5). Everyone after that starts at Level 1.

To run it in Docker:

```bash
docker build -t scpwiki .
docker run -v scpdata:/data scpwiki import
docker run -v scpdata:/data -p 8080:8080 scpwiki
```

## Migration

`scpwiki import` pulls the daily crawl of scp-wiki.wikidot.com published at [scp-data.tedivm.com](https://scp-data.tedivm.com). The crawl includes rendered HTML, wikidot source, tags, ratings, authors and edit dates. It also scrapes the wiki's series index pages to get article titles such as "The Sculpture". A full run covers about 17,800 pages and takes a few minutes.

During conversion:

- Wikidot widgets become native elements: collapsibles turn into `<details>` and tab views into tabs. Footnote links work again, and links to the wiki are rewritten as local links.
- Anomaly Classification System bars and the "Item #" and "Object Class" lines become structured metadata. The site draws its own classification header from it.
- Each page's `[[module CSS]]` is extracted from the wikidot source and kept as that page's stylesheet.
- Scripts, frames, event handlers and rating widgets are removed, and the rest is sanitised.
- Ratings, tags, authors and creation dates are kept. Every imported page links to its source and is credited under CC BY-SA 3.0.

Re-running the import updates the pages but never overwrites one that was edited locally. Pass `-force` to overwrite those too. Other options:

```bash
./scpwiki import -sets items,tales -limit 500 -cache ./dump   # partial run, caching downloads
./scpwiki scrape scp-173 scp-6000                             # fetch single pages from the wiki itself
./scpwiki titles                                              # refresh article titles only
```

## Clearance and roles

Every account has a Foundation clearance level, and the level is the role.

| Level | Designation | Can |
|---|---|---|
| 0 | Unrestricted | read public files (visitors) |
| 1 | Confidential | vote; draft pages named `sandbox:…` |
| 2 | Restricted | create pages; edit their own |
| 3 | Secret | edit any page; revert revisions |
| 4 | Top Secret | lock, hide, rename and delete pages; manage personnel up to Level 3 |
| 5 | Thaumiel | the O5 Council: everything |

Clearance is enforced on the server.

- A page can require a minimum level. Readers below it get an access-denied screen with a kill agent, and the page doesn't appear in their listings, series indexes or search results.
- Sections inside a page can require a level (`:::clearance 4`, `:::o5`, or `{{L4:a phrase}}` inline). Readers below that level get a redaction notice instead, and the hidden text is never sent to their browser. It's also left out of the search index.
- Source and history are hidden from anyone who couldn't read every section of the page.

Change a level from the command line or from the command terminal at `/_/o5`:

```bash
./scpwiki user -name someone -level 3
./scpwiki user -name newadmin -password '…' -level 5
```

## Writing

New pages use SCP Markdown: Markdown with front matter for the classification header, plus `:::` containers for the following.

- collapsibles
- documents and interview logs
- notices
- tabs
- figures
- restricted sections
- memetic kill agents
- custom `div`s

It also supports `[[wiki links]]` and automatic styling of `[REDACTED]`, `[DATA EXPUNGED]` and `████`. The full guide is at `/_/help` and lives in `internal/web/help.md`.

Pages imported from the SCP Wiki keep their HTML and are edited as HTML.

Every page can carry its own stylesheet. It's confined to the article: selectors are prefixed, `body`, `:root` and `#page-content` map to the article itself, and the article uses `contain: paint`. That means a stylesheet can't reach or cover the site interface. It also means stylesheets written for wikidot mostly work unchanged.

## Security

- Passwords are hashed with argon2id. Sessions use random tokens, and only their hashes are stored.
- Cookies are HttpOnly and SameSite=Lax. Cross-origin form posts are rejected (`http.CrossOriginProtection`).
- There's a strict Content-Security-Policy: no inline or third-party scripts, and no frames.
- All author HTML is sanitised with bluemonday. Only the renderer can mark restricted sections, so they can't be forged.
- Login and registration are rate-limited. Moderation actions and denied access attempts are written to an audit log, which is visible in the command terminal.

Behind a TLS proxy, run `serve -secure -proxy`.

## Layout

```
cmd/scpwiki         command line: serve, import, scrape, titles, user
internal/render     SCP Markdown, wikidot conversion, sanitising, clearance, CSS scoping, kill agents
internal/db         SQLite schema and queries (FTS5 search, gzip-compressed revisions)
internal/importer   SCP Wiki migration
internal/web        handlers, templates, static assets, diff
```

Run `go test ./...` to run the tests.

## Licence

Content from the SCP Wiki is © its authors, licensed under [CC BY-SA 3.0](https://creativecommons.org/licenses/by-sa/3.0/). The SCP emblem is used under the same licence. Contributions made through this wiki are released under CC BY-SA 3.0.

<details>
<summary>Things personnel are not supposed to know (spoilers)</summary>

- The Konami code starts a containment breach drill. Press Esc to end it.
- On SCP-173, look away (switch tabs) and come back.
- On SCP-055, the tab title forgets itself while you are elsewhere.
- Poke the emblem in the header five times.
- The footer's containment status changes through the day.
- A missing page offers a Class-A amnestic.
- Visiting `/_/o5` without clearance is logged as an intrusion, and the terminal says so.
- Open the browser console.

</details>
