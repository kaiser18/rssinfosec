# RSS/INFOSEC

A small, fast RSS and Atom aggregator for the feeds in `config/allinfosecnews_sources.opml`. It uses Go and renders the reading room with Go templates.

## Run

```sh
go run ./cmd/rssinfosec
```

Open http://localhost:8080. Sources are fetched concurrently, successful results appear as they arrive, and the newest 150 stories are kept in memory. The status line reports unavailable sources instead of hiding fetch failures.

Configuration:

- `ADDR=:8080` changes the listen address.
- `OPML_FILE=path/to/sources.opml` selects another OPML file.
- `DB_PATH=path/to/rssinfosec.db` changes the SQLite database location.
- `FETCH_WORKERS=16` changes the maximum number of concurrent source fetches.
- `JOB_SOURCES_FILE=config/job_sources.json` selects the supplemental job-source configuration.
- `LOG_FORMAT=text|json` controls log output format; text is the default.
- `LOG_LEVEL=debug|info|warn|error` controls log verbosity; info is the default.
- `LOG_FILE=path/to/rssinfosec.log` overrides the default log file beside the database.

See [.env.example](.env.example) for a complete local configuration example.

## Repository layout

- `cmd/rssinfosec/` — executable entry point
- `internal/app/` — application, feed, job, refresh, storage, and HTTP logic
- `web/templates/` — Go templates
- `web/static/` — browser assets
- `config/` — OPML and supplemental source configuration
- `tests/browser/` — Playwright browser checks

The **Refresh feeds** button starts a fresh fetch. Sources are checked automatically every 30 minutes, while open browser pages reload every 15 minutes to show the latest results. Articles and source health are persisted in SQLite. Pressing Ctrl-C or sending SIGTERM shuts the server down gracefully.

The Jobs column combines job listings from the OPML jobs source and Infostud IT jobs. Infostud is fetched from its public search page and kept separate from the RSS news columns.

## Browser checks

With the app running, install the browser test dependency and run:

```sh
npm install
npm run test:browser
```

Use `BASE_URL=http://localhost:8080` to target another address.

## Continuous Integration

GitHub Actions runs `go test`, `go vet`, the Playwright browser checks, and the Docker image build on pushes and pull requests.

## Deployment

Build and run with Docker, keeping the SQLite database in `/data`:

```sh
docker build -t rssinfosec .
docker run --rm -p 8080:8080 -v rssinfosec-data:/data rssinfosec
```

The container writes logs to `/data/rssinfosec.log` by default. Configure rotation with `LOG_MAX_SIZE_MB`, `LOG_MAX_BACKUPS`, and `LOG_MAX_AGE_DAYS`.

Deployment health checks should request `http://localhost:8080/health` and expect HTTP `200` with a JSON status payload.
