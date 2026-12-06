# connect-refresher

Keeps a captive-portal session alive: sends a POST request (the login) with set headers and body
when the session is lost, and/or at a set interval.

With `check_url` it GETs that address every `check_interval`; when the answer is not 2xx or does not
contain `check_expect`, it sends the login at once and checks again. Only state changes are logged
(`session lost`, `login ok`, `session restored`). With `interval` it also sends the login on a timer.

DNS is asked only for the first connection to a host: the address that worked is cached in memory
and used for as long as it answers (within 5 s), until the restart. When it stops answering, DNS is
asked again and a working address replaces it; if DNS fails too, the old address is kept and tried
first next time. So a slow or dead DNS (e.g. through a VPN while the portal session is lost) does not
break the checks and the login. HTTPS still checks the certificate against the host name.

## Configuration

Copy `config.example.json` to `config.json` and fill it in:

| Field               | Required | Description                                                    |
|---------------------|----------|----------------------------------------------------------------|
| `url`               | yes      | Address to send the request (POST) to                          |
| `check_url`         | *        | Address to GET to find out whether the session is alive        |
| `check_interval`    | no       | How often to check, default `"1m"`                             |
| `check_expect`      | no       | Text the check answer must contain, e.g. `"\"result\":true"`   |
| `interval`          | *        | Send the POST on a timer: `"30s"`, `"5m"`, `"1h30m"`           |

| `session_duration`  | no       | Portal session length from the login that opened it, e.g. `"30m"` |
| `near_end_window`   | no       | How long before the expected end to check faster, default `"2m"` |
| `check_interval_near_end` | no | Check interval inside that window (and after the end), default `"15s"` |

\* at least one of `check_url` and `interval`.

With `session_duration`, the program remembers when its own login opened the session and checks
every `check_interval_near_end` from `near_end_window` before the expected end until it sees the
session lost. Until its first own login (e.g. the session was already open at start) it checks at
`check_interval`. A session that outlives `session_duration` + `near_end_window` is treated as unknown
again.

| Field               | Required | Description                                                    |
|---------------------|----------|----------------------------------------------------------------|
| `timeout`           | no       | Request timeout, default `"30s"`                               |
| `headers`           | no       | Request headers (`{"Name": "value"}`)                          |
| `body`              | no       | Request body as a string                                       |
| `body_file`         | no       | Path to a file with the body (instead of `body`)               |
| `run_on_start`      | no       | Send right after startup, default `true`                       |
| `log_response_body` | no       | Log the response body (on 4xx/5xx it is always logged)         |

## Running

```sh
go run . -config config.json        # run in a loop
go run . -config config.json -once  # send one request and exit
```

It stops cleanly on Ctrl+C / SIGTERM.

## Building

```sh
go build -o connect-refresher .
# for the Note9 (Linux arm64):
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o connect-refresher .
```

Deployment on the Note9 (CI + auto-update): [deploy/note9/README.md](deploy/note9/README.md).

PowerShell:

```powershell
$env:GOOS="linux"; $env:GOARCH="arm64"; $env:CGO_ENABLED="0"; go build -o connect-refresher .
```
