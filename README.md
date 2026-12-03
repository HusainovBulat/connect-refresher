# connect-refresher

Sends a POST request to a set URL at a set interval, with set headers and body.

## Configuration

Copy `config.example.json` to `config.json` and fill it in:

| Field               | Required | Description                                                    |
|---------------------|----------|----------------------------------------------------------------|
| `url`               | yes      | Address to send the request to                                 |
| `interval`          | yes      | How often to send: `"30s"`, `"5m"`, `"1h30m"`                  |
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
