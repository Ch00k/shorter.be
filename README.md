# shorterbe

A URL shortener for two people, serving <https://shorter.be>.

Go, SQLite, one fly.io machine. No frontend, no accounts, no analytics.

## API

### `POST /`

Shortens a URL. Requires a bearer token.

```console
$ curl -sX POST https://shorter.be/ \
    -H "Authorization: Bearer $SHORTERBE_TOKEN" \
    -d '{"url":"https://en.wikipedia.org/wiki/URL_shortening"}'
{"slug":"g9jphp6","short_url":"https://shorter.be/g9jphp6"}
```

`400` if the URL is missing, longer than 2048 bytes, unparseable, without a
host, or not `http`/`https`. `401` without a valid token. `429` beyond five
creates a minute. The request body is capped at 4096 bytes.

### `GET /{slug}`

`302` to the stored URL with `Cache-Control: no-store`, or `404`.

A permanent `301` would be cached by browsers indefinitely and make a link
impossible to correct later, which is why this is a `302`.

### `GET /`

`200 ok`. It answers the bare domain and gives the fly health check something to
ask for that proves the process is serving.

## Slugs

Seven characters of [Crockford base32][crockford] — the digits and lower-case
letters with `i`, `l`, `o` and `u` left out, so a slug read aloud or copied off
a screen is unambiguous. That is 35 bits, or 3.4e10 possibilities.

Slugs are random rather than sequential. A counter would give shorter links but
would make every link on a public service enumerable.

Lookups are normalised the way Crockford intended: case is folded, `i` and `l`
become `1`, and `o` becomes `0`. A link typed as `G9JPHP6` or `g9jphp6` resolves
either way.

[crockford]: https://www.crockford.com/base32.html

## Configuration

| Variable   | Default                 | Meaning                                    |
| ---------- | ----------------------- | ------------------------------------------ |
| `TOKENS`   | *(required)*            | `name:token,name:token`, at least 24 chars |
| `BASE_URL` | `http://localhost:8080` | Origin used to build `short_url`           |
| `DB_PATH`  | `links.db`              | SQLite file                                |
| `PORT`     | `8080`                  | Listen port                                |

`TOKENS` maps each token to a name, which is recorded on every link it creates.
Two independently revocable tokens mean a leak can be traced to one of them and
rotated without disturbing the other. Use hex tokens (`make token`): a comma
would break parsing.

## Running locally

```console
$ export TOKENS="me:$(make -s token)"
$ make run
```

```console
$ make test     # go test
$ make cover    # coverage per function
$ make lint     # golangci-lint, linters and formatters
$ make fmt      # apply the formatters
```

`make lint` runs `golangci-lint run` and `golangci-lint fmt --diff` separately,
because `run` reports linters only and would let unformatted code through.

Install the git hooks with `pre-commit install`; they run the same two checks
plus `go mod tidy`.

`make test` leaves out `-race`, which needs a C toolchain. CI runs the race
detector on every push. The build itself is `CGO_ENABLED=0`.

## Deploying

Deployment is by tag. Pushing a tag of the form `0.1.0` makes CI lint, test,
build the image, push it to the fly registry, deploy it, and then cut a GitHub
release — in that order, so a release existing means that version is serving
<https://shorter.be>.

```console
$ git tag 0.1.0 && git push origin 0.1.0
```

CI needs one repository secret, `FLY_API_TOKEN` (`fly tokens create deploy`).
`make deploy` is the manual path for when CI is not available.

First time:

```console
$ fly apps create shorterbe
$ fly volumes create data --region fra --size 1
$ fly secrets set TOKENS="me:$(make -s token),partner:$(make -s token)"
$ fly deploy
```

Then point the domain at it:

```console
$ fly ips allocate-v4 --shared
$ fly ips allocate-v6
$ fly certs add shorter.be
```

`fly certs show shorter.be` prints the A/AAAA records to create at the
registrar. Afterwards, `make deploy`.

One machine holds the volume and a volume attaches to one machine at a time, so
a deploy stops the old machine before starting the new one. Expect a few seconds
of downtime per deploy; `strategy = "immediate"` in `fly.toml` keeps it short.

## Operations

The image is `scratch`, so there is no shell on the machine and `fly ssh console`
has nothing to run. SFTP still works, because it is served by the agent fly
injects into the machine rather than by anything in the image:

```console
$ fly ssh sftp get /data/links.db
$ fly ssh sftp get /data/links.db-wal
$ sqlite3 links.db 'SELECT slug, url, created_by, datetime(created_at, "unixepoch") FROM links ORDER BY created_at DESC LIMIT 20;'
```

Fetch the `-wal` file alongside the database. In WAL mode recent writes live
there until a checkpoint, so `links.db` on its own can be missing the newest
links.

`created_at` is the only ordering the table has: rows are stored in slug order,
and `WITHOUT ROWID` means there is no insertion counter to fall back on.

If you would rather have a shell on the box, change the final stage of the
`Dockerfile` from `scratch` to `alpine:3.22` and rebuild. It costs about 8 MB
and a package manager on a public host.

Rotate a token by setting `TOKENS` again with the new value; `fly secrets set`
restarts the machine. Links already created keep the old name in `created_by`.

### Backups

fly snapshots the volume daily and keeps snapshots for five days. That is the
whole safety net — there is no replication, and up to 24 hours of links can be
lost.

```console
$ fly volumes list
$ fly volumes snapshots list <volume-id>
$ fly volumes create data --snapshot-id <snapshot-id> --region fra --size 1
```

The restored volume then has to be attached to a machine, which means destroying
the machine holding the old volume and deploying again. **Rehearse this once on
a throwaway app.** A restore procedure that has never been run is not a backup.

## Abuse protection

Rate limiting is a token bucket per client address, held in memory — there is
one machine, so there is nothing to share. The address comes from `Fly-Client-IP`,
which can be trusted because fly-proxy is the only route to the machine from the
public internet.

- `GET /{slug}`: 20 per second, burst 40
- `POST /`: 5 per minute, burst 5

The limiter runs **ahead of** authentication, so a flood of guessed tokens costs
one map lookup rather than a set of constant-time comparisons. That ordering is
also what caps token guessing at five attempts a minute per address, which is
why there is no separate limiter for failed authentication.

Slugs that could not have been generated — anything that is not seven characters
from the alphabet — are rejected before the database is touched, so probes for
`/wp-login.php` and friends cost nothing.

The limiter map is capped at 10000 addresses. When it is full, limiters that
have refilled to their burst are evicted; if that frees nothing, new addresses
are refused. Ten thousand addresses simultaneously spending their burst against
a service with two users is an attack, and shedding load beats growing without
bound.

Request timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`,
`IdleTimeout`) bound a client that opens a connection and dribbles bytes at it.
No rate limiter catches that.

**There is no edge in front of this.** A volumetric flood reaches the machine,
and nothing in this process helps at that point. fly protects against
network-layer attacks but not application-layer ones. Putting the domain behind
Cloudflare's free tier would close that gap; it was considered and left out.

## Deliberate omissions

- **No `DELETE`.** Remove a row with `sqlite3` over sftp if it ever matters.
- **No custom slugs.** Everything is random, so there are no reserved words to
  defend and no conflict path on create.
- **No click tracking.** Redirects stay pure reads: no disk write per click.
- **No deduplication.** Shortening the same URL twice yields two slugs, which
  saves a unique index and a query on every create.
