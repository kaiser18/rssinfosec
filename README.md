# RSS/INFOSEC

A small, fast RSS and Atom aggregator for the feeds in `allinfosecnews_sources.opml`. It uses only the Go standard library and renders the reading room with Go templates.

## Run

```sh
go run .
```

Open http://localhost:8080. The first load fetches all sources concurrently, keeps the newest 150 stories, and silently skips unavailable feeds.

Configuration:

- `ADDR=:8080` changes the listen address.
- `OPML_FILE=path/to/sources.opml` selects another OPML file.

The **Refresh feeds** button starts a fresh fetch. Feed contents are fetched on startup and held in memory; no database or credentials are needed.

The Jobs column combines job listings from the OPML jobs source and Infostud IT jobs. Infostud is fetched from its public search page and kept separate from the RSS news columns.
