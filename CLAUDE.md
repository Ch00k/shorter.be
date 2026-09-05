# shorterbe

A URL shortener for two people, serving <https://shorter.be>.
Go, SQLite, one fly.io machine in `fra`. No frontend.

`README.md` documents the API, configuration, deployment and operations. This
file records the context behind the code that the code itself does not carry.

## Lifecycle stage

**Alpha (0.0.x).** Not yet deployed, no users, no data worth preserving.
Breaking changes are free: change the schema in place, drop columns, rename
endpoints. There is no migration framework and no backward compatibility layer,
and neither should be added before the service is actually in use.

Revisit this once links exist that someone has shared. From that point on a slug
that has been handed out must keep resolving, which makes the `links` table the
one thing that cannot break.

## Layout

Single `main` package, about 450 lines.

| File            | Contents                                                |
| --------------- | ------------------------------------------------------- |
| `main.go`       | Config from the environment, wiring, graceful shutdown  |
| `store.go`      | SQLite open and pragmas, schema, `create`, `lookup`     |
| `slug.go`       | Alphabet, generation, normalisation, validation         |
| `handlers.go`   | Routes and the three handlers                           |
| `middleware.go` | Rate limiting, bearer token auth, client address        |

## Decisions worth not relitigating

- **Random slugs, not a sequential counter.** A counter gives shorter links but
  makes every link on a public service enumerable.
- **32-character alphabet.** It is what lets `newSlug` mask a random byte to
  five bits and draw uniformly. Changing the alphabet's length breaks that.
- **302, not 301.** A permanent redirect is cached by browsers indefinitely,
  which would make a link impossible to correct later.
- **`WITHOUT ROWID`.** The slug lookup becomes one b-tree descent. It also means
  the table has no insertion order, which is why `created_at` exists.
- **`created_at` and `created_by` have no reader today.** They are kept because
  neither can be reconstructed after the fact: adding them later would leave
  every existing link blank. `created_by` is the handle for deciding which token
  to rotate after a leak.
- **`SetMaxOpenConns(1)`.** Serialising every query costs nothing at point-lookup
  latency and rules out `SQLITE_BUSY` without a reader/writer pool split.
- **Rate limiting runs ahead of authentication.** That ordering is what makes a
  flood of guessed tokens cheap, and what caps guessing at five attempts a
  minute per address. It is why there is no second limiter for failed auth.
- **No edge in front.** Cloudflare was considered and left out; a volumetric
  flood reaches the machine. Deliberate, not an oversight.

Also deliberately absent: `DELETE`, custom slugs, click tracking, URL
deduplication. See the closing section of `README.md`.

## Working on it

`make test`, `make lint`, `make cover`, `make fmt`. Use the Makefile.

Deployment is by tag: CI lints, tests, builds the image, pushes it to the fly
registry, deploys, then cuts a GitHub release. `make deploy` is the manual
fallback. The one repository secret is `FLY_API_TOKEN`.

`make lint` runs `golangci-lint run` **and** `golangci-lint fmt --diff`. `run`
reports linters only, so without the second pass unformatted code reaches main.
CI does the same for the same reason.

Tests run against real SQLite in a temp directory — there are no mocks. Handlers
log on the paths tests exercise, so `TestMain` silences the default logger and
the tests that assert on error output install `captureLogs`. Keep it that way:
test output should stay pristine.

The race detector needs a C toolchain, which this machine does not have, so
`make test` leaves out `-race` and CI runs it instead. The build itself is
`CGO_ENABLED=0`, because `modernc.org/sqlite` is pure Go and that is what makes
the `scratch` image possible.

`scratch` also means there is no shell on the machine: `fly ssh console` will
not work, `fly ssh sftp` will.
