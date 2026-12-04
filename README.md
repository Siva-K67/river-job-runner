# river-job-runner

A small Go server that runs tests against a URL in the background and shows the result live.

## What this server does (in simple words)

This server checks whether another server is set up correctly. You give it a URL. It runs a few checks against that URL in the background, so you do not have to wait, and it keeps the results so you can read them at any time.

You send two things:
- **A URL**, for example `https://example.com`.
- **A type**, `AIU` or `AIP`. These are the two kinds of server it can check. Today both get the same checks.

The server answers right away with an **id**. You use that id later to read the result.

**The checks** (three today, run one after another):

| Check | What it asks, in simple words |
|---|---|
| `TLS configured` | Is the URL secure (`https://`) with a valid certificate? TLS is the technology that makes `https` secure. If yes, the message also shows which TLS version the server uses, for example "TLS 1.3 is configured and verified." |
| `Notification endpoint` | Does the server have an address for notifications, `/dhruva/v1/consent/notification`? The check sends one request there. Any answer except "404 not found" means it exists. |
| `DPoP token validation` | A placeholder for now. It only checks that the URL answers. It does not check any DPoP token yet. |

**The result words:**
- `QUEUED`: waiting to start.
- `RUNNING`: running now.
- `PASS`: the check passed.
- `FAIL`: the check ran and found a problem.
- `ERROR`: something unexpected went wrong.
- `ABORTED`: the check did not finish, because it took too long or the job was stopped.

The whole run is `PASS` only when every check is `PASS`.

**Example.** You send `https://example.com` with type `AIU`. The server answers `202` with an id. A moment later you read the run with that id. It shows three checks, each with a status and a short message, for example `TLS configured` = `PASS`, "TLS 1.3 is configured and verified."

**The addresses of the server.** All of them start with `/testserver`:

| Address | What it does |
|---|---|
| `GET /testserver/healthz` | Says the server is up |
| `POST /testserver/test` | Starts a run for a URL and a type |
| `GET /testserver/test/{id}` | Reads one run with its live results |
| `POST /testserver/test/results/latest` | Reads the caller's latest run for a type and URL |
| `POST /testserver/admin/test/results/latest` | Reads the latest run of an organization for a type and URL |

Examples with real requests are in [Use it](#use-it).

## For DevOps: set it up

### What you need

| Need | Details |
|---|---|
| Postgres **18 or newer** | The table uses the `uuidv7()` function, which older versions do not have. River (the job queue) also keeps its jobs in this Postgres, so there is no other service to run. |
| A database and a database user | The user needs `CREATE` on the database. See step 1. |
| Network: server to Postgres | The server connects to Postgres with `DATABASE_URL`. |
| Network: server to the URLs it tests | The server must be able to reach the URLs people give it, over `http` and `https`, on whatever ports they use. |
| Network: callers to the server | The server listens on `HTTP_ADDR` (default `:8080`). |
| Go, only to run the migrations | [goose](https://github.com/pressly/goose) runs the migrations. Install it with `go install github.com/pressly/goose/v3/cmd/goose@v3.29.0`. The migration files are in `db/migrations`. |

### Step 1: database and user

Run these as an admin user in `psql`. Use any database name. `river` is used below. The user needs `CREATE` on the database because the migration creates the `river` schema.

Create the user:

```
CREATE USER testserver_app WITH PASSWORD '<password>';
```

Let it create schemas:

```
GRANT CREATE ON DATABASE river TO testserver_app;
```

Create the schema for this app's tables. This must be done by hand, because goose creates its own history table in this schema before it runs any migration:

```
CREATE SCHEMA IF NOT EXISTS testserver AUTHORIZATION testserver_app;
```

### Step 2: migrations

The connection string must include `search_path=testserver`. That tells Postgres which schema holds this app's tables. The SQL files contain no schema names.

```
goose -dir db/migrations postgres "postgres://testserver_app:<password>@<host>:5432/river?search_path=testserver" up
```

This creates `testserver.instance_test_runs`, goose's history table `testserver.goose_db_version`, and the empty `river` schema. Running it again is safe.

### Step 3: start the server

River creates its own tables (`river_job`, `river_queue` and others) in the `river` schema when the server starts. You do nothing for that. See [Set up River](#set-up-river).

Run the server as a plain program. It needs `openapi.yaml` in its working directory, or `OPENAPI_PATH` pointing to it:

```
go build -o river-job-runner .
```

```
DATABASE_URL="postgres://testserver_app:<password>@<host>:5432/river?search_path=testserver" ./river-job-runner
```

Or run it with Docker. The `Dockerfile` builds an image of the server only. It does not start Postgres and does not run migrations, so steps 1 and 2 must be done first. The image listens on port 8080:

```
docker build -t river-job-runner .
```

```
docker run -p 7000:8080 -e DATABASE_URL="postgres://testserver_app:<password>@<host>:5432/river?search_path=testserver" river-job-runner
```

### Settings

All settings are environment variables. See [.env.example](.env.example) for the list with defaults. The server does not read that file by itself.

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `DATABASE_URL` | Yes, in real use | `postgres://postgres:river@localhost:5434/river?search_path=testserver` | Postgres connection string. It must include `search_path`. The server refuses to start without it, so it never silently uses the `public` schema. The default is only for a local development database. |
| `HTTP_ADDR` | No | `:8080` | Address the server listens on |
| `OPENAPI_PATH` | No | `openapi.yaml` | The OpenAPI spec that every request is checked against |
| `RIVER_MAX_WORKERS` | No | `5` | How many runs can happen at the same time |
| `RIVER_JOB_TIMEOUT` | No | `5m` | A run taking longer than this is cancelled. Keep it larger than the number of checks times `TEST_TIMEOUT` |
| `TEST_TIMEOUT` | No | `30s` | One check taking longer than this is aborted, and the next check still runs |

### Check that it works

```
curl http://localhost:8080/testserver/healthz
```

It should answer `200` with `{"type":"urn:dhruva:cm:Success","title":"Success","results":{"status":"ok"}}`. Use this address for a load balancer or a monitor. To see River's tables (`psql` does not accept `search_path` in the URL, so leave that part out here):

```
psql "postgres://testserver_app:<password>@<host>:5432/river" -c "\dt river.*"
```

### Good to know when running it

- **Logs.** The server writes plain text lines to its error output (stderr): one line for every request and one for every check status change.
- **Shutdown.** On Ctrl+C (SIGINT) or SIGTERM (what `docker stop` and Kubernetes send) the server finishes requests that are in progress (it waits up to 15 seconds) and stops. A run that is still going is cancelled and shows as `ABORTED` with the message "The job was cancelled.", so people can see it did not finish. If you run it in Docker or Kubernetes, make the stop grace period longer than 15 seconds (`docker stop` waits 10 seconds by default; use `docker stop -t 20`).
- **Data grows.** Finished jobs are never deleted from `river.river_job`, and runs stay in `testserver.instance_test_runs`. This keeps the full history. Clean the tables up yourself if they get too big.
- **No login check.** The server does not check logins. It trusts the `x-dhruva-user-id` header that the caller sends, and the admin address needs no header at all. Run it on an internal network or behind a gateway that does the authentication.
- **The password is in `DATABASE_URL`.** Pass it as a secret and do not commit it.

## How it works (details)

You send the server a URL. It starts **one background job** (using [River](https://riverqueue.com), a job queue that stores jobs in Postgres). The job runs all the "instance tests" against that URL, one after another.

While the job runs, the status of every test is saved on the job's database row and on the run's row in `testserver.instance_test_runs`. You can read it at any time with `GET /testserver/test/{id}`, so you can watch tests go from `QUEUED` to `RUNNING` to `PASS`, `FAIL` or `ERROR`.

The job runs the tests for the request's `instance_type`: `aiuTests` for `AIU` and `aipTests` for `AIP` (both in `internal/instancetests/instancetests.go`). They are the same list for now.

The tests today (the same for `AIU` and `AIP`):

| Test | What it checks | Result |
|---|---|---|
| `TLS configured` | The URL is `https://` and a TLS connection with a valid certificate can be made | `PASS` with the TLS version it found: "TLS 1.3 is configured and verified." `FAIL` with "TLS is not configured. The URL starts with http, not https." for an `http://` URL. `FAIL` with "TLS is not configured. A secure connection could not be made." if an `https://` URL cannot make a TLS connection |
| `Notification endpoint` | `POST <url>/dhruva/v1/consent/notification` with an empty JSON body `{}`. Any answer except 404 means the endpoint exists (even 400 or 401) | `PASS` with "Notification endpoint is accessible." `FAIL` with "Notification endpoint is not configured." on a 404. `FAIL` with "Notification endpoint could not be reached." if there is no answer at all |
| `DPoP token validation` | A placeholder for now. It does not check any DPoP token yet. It only makes sure the URL exists, meaning it answers a request (any status) | `PASS` with "DPoP token successfully validated." `FAIL` with "DPoP token could not be validated. The URL could not be reached." if the URL does not answer |

Status meanings:
- `FAIL`: the test ran properly and found a problem.
- `ERROR`: something unexpected happened, like a panic.

## For developers: set up on your machine

You need Go and Docker. The commands below are for Windows PowerShell.

Start Postgres (the server expects it on port 5434):

```
docker run -d --name river-pg -e POSTGRES_PASSWORD=river -e POSTGRES_DB=river -p 5434:5432 postgres:18-alpine
```

Install the two database tools once (goose runs the migrations, sqlc generates the Go code from the SQL):

```
go install github.com/pressly/goose/v3/cmd/goose@v3.29.0
```

```
go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
```

This app's tables go in the schema named by `search_path` in `DATABASE_URL` (here `testserver`). The SQL files contain no schema names. Create that schema once. goose cannot do it, because it creates its own history table `goose_db_version` in that schema before it runs any migration:

```
docker exec river-pg psql -U postgres -d river -c "CREATE SCHEMA IF NOT EXISTS testserver"
```

Then run the migrations. They create the `testserver.instance_test_runs` table and the `river` schema (for River's tables):

```
goose -dir db/migrations postgres "postgres://postgres:river@localhost:5434/river?search_path=testserver" up
```

If you have `make`, `make tools`, `make migrate-up` (reads `DATABASE_URL` from a `.env` file) and `make sqlc` do the same.

If port 8080 is already used on your machine, pick another port. This only lasts for the current terminal window:

```
$env:HTTP_ADDR = ":7000"
```

Start the server (River creates its own tables on startup):

```
go run .
```

Leave this window open. It prints one line each time a test status changes. Stop it with Ctrl+C.

All settings are explained in [Settings](#settings) above.

## Set up River

River is the job queue. It keeps its jobs in Postgres, so there is nothing extra to install. It needs three things:

1. **A database URL.** River uses the same `DATABASE_URL` as the rest of the server (see [Settings](#settings)).
2. **A `river` schema.** River keeps its tables in their own schema, called `river`, separate from this app's `testserver` schema. The goose migration creates it (`CREATE SCHEMA IF NOT EXISTS river`), so run the migrations first (see [Setup](#for-developers-set-up-on-your-machine)).
3. **Its tables.** You do not create these. When the server starts, it runs River's own migrations and creates the tables in the `river` schema. This is safe to run on every start. If the tables already exist, nothing changes.

River creates these tables:

| Table | What it holds |
|---|---|
| `river_job` | One row per job. Here, one job is one test run |
| `river_queue` | The queues. This app uses only the `default` queue |
| `river_leader` | Which server is the leader when several servers run |
| `river_notification` | Messages that wake the workers up |
| `river_migration` | Which River migrations have run |

To see them (with the Postgres from [Setup](#for-developers-set-up-on-your-machine)):

```
docker exec river-pg psql -U postgres -d river -c "\dt river.*"
```

To see the jobs and how each one ended:

```
docker exec river-pg psql -U postgres -d river -c "SELECT id, state, attempt, created_at, finalized_at FROM river.river_job ORDER BY id DESC LIMIT 5"
```

How this app uses River:
- Every `POST /testserver/test` adds one job. A River worker then runs all the tests one after another.
- `RIVER_MAX_WORKERS` is how many jobs run at the same time. `RIVER_JOB_TIMEOUT` cancels a job that runs too long. Both are in [Settings](#settings).
- Finished jobs are never deleted, so the full run history stays in `river.river_job`.

## Run with Docker

The `Dockerfile` builds an image of the server only. It does not start Postgres and does not run the migrations. First do the Postgres, schema and migration steps from "For developers: set up on your machine" above, so the database is ready. Docker must be running. In PowerShell, build the image:

```
docker build -t river-job-runner .
```

Then start the server. Inside a container `localhost` is the container itself, so on Docker Desktop use `host.docker.internal` for the Postgres on your computer. The server is then on http://localhost:7000:

```
docker run -p 7000:8080 -e DATABASE_URL="postgres://postgres:river@host.docker.internal:5434/river?search_path=testserver" river-job-runner
```

## Use it

Open a **second** PowerShell window. The examples use port 7000. Change it if you used another port.

Check the server is up:

```
Invoke-RestMethod http://localhost:7000/testserver/healthz
```

Start a test run. The caller is identified by the `x-dhruva-user-id` header. The server saves a row in `testserver.instance_test_runs`, queues the job, and answers right away with the row inside `results` (`id`, `organization_id`, `url`, `instance_type`, `status`, `created_at`, `updated_at`):

```
Invoke-RestMethod -Method Post -Uri http://localhost:7000/testserver/test -ContentType "application/json" -Headers @{"x-dhruva-user-id"="0192f5a0-7c1e-7a3b-9d2e-4b6f8a1c3e5d"} -Body '{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"http://localhost:7000/nothing-here","instance_type":"AIU"}'
```

`type` must be `instance`. `url` must be a full http or https URL. `instance_type` must be `AIU` or `AIP`. `organization_id` must be a UUID. The header must be a valid UUID. A bad request returns HTTP 400. The list of problems, keyed by field name, is in `context`.

Every answer, success or error, uses the shared envelope from `dan-common`: success has `type`, `title` and `results`; errors have `type`, `title`, `detail` and sometimes `context`.

Read a run (use the `id` from the last step, and the same header). Each call asks River for the latest job state and test results, saves them on the row, and returns them (the job also saves them itself while it runs):

```
Invoke-RestMethod http://localhost:7000/testserver/test/<id> -Headers @{"x-dhruva-user-id"="0192f5a0-7c1e-7a3b-9d2e-4b6f8a1c3e5d"} | ConvertTo-Json -Depth 6
```

Example answer:

```json
{
  "type": "urn:dhruva:cm:Success",
  "title": "Success",
  "results": {
    "id": "0192f5a1-2b3c-7d4e-8f5a-6b7c8d9e0f1a",
    "url": "http://localhost:7000/nothing-here",
    "instance_type": "AIU",
    "status": "FAIL",
    "created_at": "2026-11-30T09:26:10.8Z",
    "updated_at": "2026-11-30T09:26:10.9Z",
    "report": {
      "tests": [
        { "test_name": "TLS configured", "status": "FAIL", "message": "TLS is not configured. The URL starts with http, not https.", "created_at": "2026-11-30T09:26:10.879Z", "updated_at": "2026-11-30T09:26:10.9Z" },
        { "test_name": "Notification endpoint", "status": "PASS", "message": "Notification endpoint is accessible.", "created_at": "2026-11-30T09:26:10.879Z", "updated_at": "2026-11-30T09:26:10.95Z" },
        { "test_name": "DPoP token validation", "status": "PASS", "message": "DPoP token successfully validated.", "created_at": "2026-11-30T09:26:10.879Z", "updated_at": "2026-11-30T09:26:11.0Z" }
      ]
    }
  }
}
```

A run that does not exist, or that belongs to another user, returns 404 (`urn:dhruva:cm:NotFound`). A missing or invalid header returns 400. All times are UTC.

The run `status` and each test's `status` use the same words:

| Status | Meaning |
|---|---|
| `QUEUED` | Waiting (the job is in the queue, or the test has not started yet) |
| `RUNNING` | The job is running (for a test: it is running now) |
| `PASS` | The job finished and every test passed |
| `FAIL` | The job finished and at least one test failed (an assertion did not hold) |
| `ERROR` | At least one test hit an unexpected error, or the job crashed. `ERROR` wins over `FAIL`. |
| `ABORTED` | A test did not finish. Its `message` says why. Priority when several things happen: `ERROR`, then `ABORTED`, then `FAIL`. |

A test is `ABORTED` in two ways:
- **One test went over `TEST_TIMEOUT`:** only that test is `ABORTED` ("The test timed out after 30s."). The next tests still run.
- **The whole job was killed** (it ran longer than `RIVER_JOB_TIMEOUT`, was cancelled, or the server shut down): the test that was running and every test that had not started are `ABORTED` ("The job timed out after 5m0s."). No more tests run.

Every test inside `report` always has a `message` (for example "TLS 1.3 is configured and verified." or "Waiting to run."). `created_at` is when the job started, and `updated_at` changes when that test finishes.

The job updates the row in `testserver.instance_test_runs` itself every time a test changes, so `status` and `report` stay current even if nobody calls `GET /testserver/test/<id>`. The GET call also re-reads the job from River and saves what it finds, which fixes the row if the job ended in a way the job itself could not report (for example it crashed).

## Watch it live in the terminal

The tests finish in milliseconds, so there is usually nothing to watch. To see the status change, use a server that accepts the connection and then never answers. The TLS test stays `RUNNING` for 10 seconds and ends as `FAIL`, and then the notification test and the DPoP test do the same.

**Window 3:** run this and leave it open:

```
$l = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 9000); $l.Start(); $open = New-Object System.Collections.ArrayList; while ($true) { [void]$open.Add($l.AcceptTcpClient()) }
```

**Window 2:** start a job and watch it in one command (run both parts together so the watch starts straight away):

```
$h = @{"x-dhruva-user-id"="0192f5a0-7c1e-7a3b-9d2e-4b6f8a1c3e5d"}; $id = (Invoke-RestMethod -Method Post -Uri http://localhost:7000/testserver/test -ContentType "application/json" -Headers $h -Body '{"type":"instance","organization_id":"0192f5a1-2b3c-7d4e-8f50-6a7b8c9d0e1f","url":"https://127.0.0.1:9000/","instance_type":"AIU"}').results.id; 1..50 | % { $r = Invoke-RestMethod http://localhost:7000/testserver/test/$id -Headers $h; "$($r.results.status)  " + (($r.results.report.tests | % { "$($_.test_name)=$($_.status)" }) -join "  "); Start-Sleep -Milliseconds 500 }
```

You will see output like this (each line repeats for about 10 seconds while that test waits):

```
RUNNING  TLS configured=RUNNING  Notification endpoint=QUEUED  DPoP token validation=QUEUED
RUNNING  TLS configured=FAIL  Notification endpoint=RUNNING  DPoP token validation=QUEUED
RUNNING  TLS configured=FAIL  Notification endpoint=FAIL  DPoP token validation=RUNNING
FAIL  TLS configured=FAIL  Notification endpoint=FAIL  DPoP token validation=FAIL
```

## Run the automated tests

Docker must be running. The tests start their own Postgres.

```
go test ./...
```

## Folders

```
main.go                       starts everything (config, database, River, HTTP server)
openapi.yaml                 the API spec that requests are checked against
Dockerfile                   builds the server image
internal/config              reads settings from environment variables
internal/api                 HTTP routes, handlers, logging and panic recovery
internal/instancetests       the instance tests and the River job that runs them
internal/livestatus          runs tests one by one and saves the live status JSON
internal/db/sqlc             Go code generated by sqlc from db/queries (do not edit by hand)
internal/testdb              starts Postgres in Docker and applies the migrations for the tests
db/migrations                goose migration files
db/queries                   SQL queries that sqlc turns into Go code
```

To add a new test, write a function in `internal/instancetests/tests.go` that returns `livestatus.NewTest("name", func...)`, and add it to `aiuTests` and `aipTests` in `internal/instancetests/instancetests.go`. The function returns the message to show and an error. Return a message and `nil` for a `PASS`, and `livestatus.Failf(...)` for a `FAIL`. Any other error, or a panic, becomes `ERROR`.
