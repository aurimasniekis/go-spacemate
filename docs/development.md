# Development

`make dev` runs the server on 127.0.0.1:8097 and Vite on
<http://127.0.0.1:5173>, which reloads changes of the interface at once. The
data is in `.data/dev`; delete it to start again. Restart after changes in Go.

`make demo` builds the interface and runs the server with demo data on
<http://localhost:8098>, in a temporary directory: it starts the same every
time. `DEMO_LISTEN=127.0.0.1:9000` picks another address. Whoever reaches the
address can sign in, so keep it on your machine. `DEMO_FLAGS=-claude` uses the
real Claude Code.

The data is in `cmd/demo/data.go` and goes in through the API. Add your own
module's there when you add the module; a test checks that it still fits.

## Against a real SpaceMan

The contract test runs when it knows one. Use a throwaway server: it creates
inbox items.

```sh
export SPACEMATE_TEST_SPACEMAN_URL=http://127.0.0.1:8080
export SPACEMATE_TEST_SPACEMAN_READ_TOKEN=… SPACEMATE_TEST_SPACEMAN_INBOX_TOKEN=…
export SPACEMATE_TEST_SPACEMAN_SPACE=spc_…
# Optional: also asks the space one question.
export SPACEMATE_TEST_SPACEMAN_ASK_TOKEN=…
go test ./internal/spaceman
```

## Documentation site

`docs/` is a [VitePress](https://vitepress.dev) site. `make docs-dev` shows it
while you write, `make docs` builds it and fails on links that lead nowhere. A
new page also goes into the sidebar in `docs/.vitepress/config.ts`.

`make screenshots` takes the pictures in `docs/public/screenshots` from the
demo. Run it when the interface changed.

`.github/workflows/docs.yml` publishes it to GitHub Pages from `main`. Turn that
on once: in the repository's Settings, Pages, choose "GitHub Actions" as the
source, then run the workflow by hand.

## Releases

Move the entries in `CHANGELOG.md` below the new version, commit, and push a tag
such as `v1.2.0`. `.github/workflows/release.yml` then builds the archives and
the container image and drafts the GitHub release; read it and publish it there.
`make release-check` builds the archives on your machine.

## Generated files

`make gen` writes `api/openapi.yaml`, `spacemate.example.yaml`,
`docs/reference/environment.md`, `web/src/api.gen.ts` and
`web/src/routeTree.gen.ts`. Commit them; CI checks that they are current.

## Tests

| Command | What |
| ------- | ---- |
| `make test`, `make race` | Go, most of it through HTTP against a whole server |
| `make web-check` | types, lint and unit tests of the interface |
| `make web build e2e` | a browser against the binary: every page on a desktop and a phone with accessibility checks, and whole journeys |

`make build` embeds the interface that `make web` built last, so run both
before `e2e`. Once before: `cd web && pnpm exec playwright install chromium`.
Pictures of every page are in `web/test-results/pictures`; look at them after a
visual change, since a test cannot see that something is ugly.

## ts-x-ui

The interface library comes from npm. To take another version:

```sh
cd web && pnpm add @aurimasniekis/ts-x-ui@<version>
```

To try changes of the library before they are released, pack a checkout of it
into `web/vendor`. Go back to a released version before you commit:

```sh
make ui TSXUI=../path/to/ts-x-ui
cd web && pnpm add @aurimasniekis/ts-x-ui@<version> && rm -r vendor
```

The file is named after its content, because pnpm does not notice a changed
file under the same name.

## go-x

For a local checkout use a workspace, which git ignores through your own
excludes: `go work init . ../go-x/<package>`. Never commit a `replace` with a
path of your machine.
