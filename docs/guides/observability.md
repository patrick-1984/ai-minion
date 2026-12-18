# Log export: syslog and OpenTelemetry

Back to the [README](../../README.md).

The Hub and every Worker write their log to standard error (and the Worker keeps its recent lines in memory, see [troubleshooting](troubleshooting.md)). Since v0.14.0 each of them can also send its log records to a **syslog server** and to an **OpenTelemetry collector**, each with its own switch, endpoint and level. This page covers both, how secrets are kept out of them, and how to see what a sink is doing.

- [What leaves the machine](#what-leaves-the-machine)
- [Levels](#levels)
- [Syslog](#syslog)
- [OpenTelemetry](#opentelemetry)
- [Hub: settings page, environment and live changes](#hub-settings-page-environment-and-live-changes)
- [Worker: flags, environment and the service](#worker-flags-environment-and-the-service)
- [Worker traffic log](#worker-traffic-log)
- [Subscription usage metrics](#subscription-usage-metrics)
- [Worker traffic metrics](#worker-traffic-metrics)
- [Compliance monitoring](#compliance-monitoring)
- [Status and problems](#status-and-problems)
- [A collector example](#a-collector-example)
- [Settings reference](#settings-reference)

## What leaves the machine

A record goes to a remote sink only after it was cleaned, in this order:

1. **Human notices stay local.** One record carries a working credential on purpose, for the person at the console: the generated initial admin password of a new Hub. It keeps its level and text on standard error (and `docker logs`); no remote sink ever receives them.
2. **Known secrets are masked** in the message and in every attribute (also attributes bound to a logger and members of groups): values of secret attribute names (`password`, `token`, `key`, `authorization`, `cookie`, `api_key`, ...), the user information and the query of every URL, pairing codes `MN-XXXX-XXXX` (with or without dashes, any case), and Minion's own secret formats: API keys `mn_...`, invitation keys `mnk_<fingerprint>.<secret>` (the fingerprint stays) and join tokens `mnj1-...`. Errors are rendered with URLs cut to scheme and host. A value that is not text (a struct, a map) is turned into JSON first; members with a secret name are masked at any depth, then the text is masked like any other text. Invalid UTF-8 is replaced (a collector rejects a whole batch for one invalid string).
3. **Sizes are capped**: the message at 4 KiB, one text attribute at 2 KiB, the whole record at 16 KiB, cut on a character boundary with `…[truncated N bytes]`.

What is **not** masked: a secret that does not have one of these exact forms, for example someone else's password inside a free-text error, or a pairing code typed as eight characters without `MN`. Minion does not guess secrets from their look. If your logs can carry such text, mask it at the collector (the [example](#a-collector-example) has a `transform` and a `redaction` processor for that).

The rule of the local log still holds: Minion never logs terminal content, message bodies, passwords, keys or secrets.

## Levels

Every sink has its own level, independent of `log_level`. The levels are the same four as everywhere: `debug`, `info`, `warn`, `error` (default `info`). A record is built once and handed to every destination whose level it meets, so a debug record costs nothing when no destination wants debug.

| Process | Standard error (and the Worker's in-memory log) | `syslog_level`, `otel_level` | Remote debug (`worker_debug`) |
| --- | --- | --- | --- |
| Hub (`minion hub serve`) | `log_level`: environment, then the panel, then `-v` / `verbose`, then `info`. **The panel value applies at once** (before v0.14.0 a `log_level` stored in the panel did nothing). | per sink: environment, then the panel, then `info` | not available on the Hub |
| Worker daemon (`worker run`, the service) | as before: `--debug`, then `log_level`, then `-v`, then `verbose`, then `info`; flag, then environment, then the config file | per sink: flag, then environment, then the config file, then `info` | lowers standard error and the in-memory log only; the sinks keep their level, so a Hub administrator cannot raise what leaves the Worker machine |
| One-shot commands (`minion <op>`, `minion mcp`) | as before | never exported | not available |

## Syslog

Turn it on with `syslog=on` and an endpoint:

| Endpoint | Transport |
| --- | --- |
| `udp://host:514` | RFC 5426: one message per datagram. Lossy, and a datagram larger than the path allows is dropped by the network. |
| `tcp://host:601` | RFC 6587 with octet counting (`<length> <message>`). |
| `tls://host:6514` | RFC 5425: TLS 1.2 or newer with octet counting. The server certificate is checked against the system roots or `syslog_ca_file`; `syslog_client_cert_file` and `syslog_client_key_file` add a client certificate (mutual TLS). |

Each message is RFC 5424 with facility `local0`:

```text
<134>1 2026-11-18T20:48:01.123456+01:00 hub-1 minion-hub 4242 workers - ﻿{"time":"2026-11-18T20:48:01.123456789+01:00","level":"INFO","msg":"worker connected","component":"workers","worker_id":"0193..."}
```

- Severity: `debug` 7, `info` 6, `warn` 4, `error` 3. APP-NAME is `minion-hub` or `minion-worker`, PROCID the process id, MSGID the record's `component` (or `-`). Structured data is `-`.
- The message (MSG) starts with the UTF-8 byte order mark and is one JSON object, the same shape as the JSON lines on standard error.
- `syslog_max_bytes` (default 2048, 480 to 65000) is the size of the whole message. A larger record loses its largest attributes first and gets `"truncated":true`; if that is not enough, the message text is cut. The result is always valid JSON. 2048 is what RFC 5425 and RFC 5426 say a receiver should accept and 480 what every IPv4 receiver must accept; use TCP or TLS for large records.
- The receiver must expect octet counting on TCP and TLS: rsyslog `imtcp` with `SupportOctetCountedFraming="on"`, syslog-ng `syslog()` source, or the OpenTelemetry Collector `syslog` receiver with `enable_octet_counting: true`.

Logging never waits for the server: records go into a queue of 1000 that drops the oldest record when it is full. Connecting, the TLS handshake and each write give up after 5 seconds; then the sink reconnects with a growing pause (1 second up to 1 minute, with jitter).

## OpenTelemetry

Turn it on with `otel=on` and an endpoint. Minion sends OTLP over HTTP with protobuf and gzip (the OpenTelemetry default; port 4318), not gRPC.

- `otel_endpoint` is the base URL, for example `http://collector:4318` or `https://otel.example.com`; Minion sends logs to `<base>/v1/logs`.
- Without `otel_endpoint`, the standard variables work: `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` is used **as is** (the full URL), otherwise `OTEL_EXPORTER_OTLP_ENDPOINT` plus `/v1/logs`.
- **Headers** (for example an `Authorization` header or a tenant id) are one `Name: value` per line (names are case-insensitive; a name given twice is refused), in `otel_headers` on the Hub (a secret: stored encrypted, or `MINION_OTEL_HEADERS_FILE`) or in the file named by `otel_headers_path` on a Worker. `OTEL_EXPORTER_OTLP_HEADERS` and the per-signal header variables are **ignored** (with a warning that names only the variable): Minion reads secrets only from files, the panel or its own config, and passes every exporter option itself so that no header value can end up in an error message.
- The endpoint URL must not have a query, a fragment or percent-encoded path characters. Minion does not follow redirects (a `307` or `308` would send the batch and its headers to another address), and it never shows what a collector sends back with an error: the status and the diagnostics name the HTTP status code or the connection problem only.
- `https://` uses the system roots or `otel_ca_file`; `otel_client_cert_file` and `otel_client_key_file` add a client certificate. `http://` to another machine works but sends records and headers unencrypted; the Hub warns at start.
- Each record carries the resource `service.name` (`minion-hub` or `minion-worker`), `service.version`, `service.instance.id` (the Hub keeps a stable id in its data directory; an enrolled Worker uses its Worker id, which is also `minion.worker.id`; a Worker that is not enrolled yet uses a new id per start) and `host.name`. `OTEL_RESOURCE_ATTRIBUTES` and `OTEL_SERVICE_NAME` are honoured.
- Records are sent in batches (up to 256 every second, queue 1024; a record that finds the queue full is dropped and counted as `queue_full`). A request times out after 5 seconds and is retried for at most 30 seconds.

## Hub: settings page, environment and live changes

On the Hub, open **Administration > Hub settings > Log export**. The section is saved as a whole with **Save section**: the Hub checks the switch, endpoint, headers, certificate files and level together and refuses a combination that cannot work (for example `syslog=on` without an endpoint, or a CA file with a `udp://` endpoint) before anything is stored. A saved change applies at once, without a restart: the Hub builds the new sink, switches to it and drops what the old sink had not sent yet, so that no record queued for the old endpoint or credential is sent with the new one (an export in progress is cancelled). If someone else changed a setting of the section after you loaded the page, the save is refused; reload the page. If a saved configuration cannot be applied (for example a key file disappeared), both sinks are switched off and the section shows why; this also applies at Hub start, which never fails because of a sink setting. A save that keeps the stored headers also checks that they did not change since the page was loaded. The header field takes several lines; leave it empty to keep the stored headers.

When the headers or a client key come from the environment, the endpoint of that sink must come from the environment too: the panel cannot send a deployer's credential to another destination.

A setting set by an environment variable (`MINION_SYSLOG`, `MINION_OTEL_ENDPOINT`, ...) is read-only in the panel, as every Hub setting. The certificate settings take paths, set with `MINION_SYSLOG_CA_PATH`, `MINION_OTEL_CLIENT_KEY_PATH` and so on (variables that end in `_FILE` are reserved for secrets). A key file must be readable by its owner only (mode 0600).

Through the API or the CLI, `settings_set` takes a batch:

```sh
minion settings_set --changes '[{"key":"otel","value":"on"},{"key":"otel_endpoint","value":"https://otel.example.com"}]'
minion settings_set --changes - < rotation.json   # a batch with otel_headers: standard input only
```

A Docker example that sends the Hub's log to a collector in the same Compose project:

```yaml
environment:
  MINION_OTEL: "on"
  MINION_OTEL_ENDPOINT: http://otel-collector:4318
  MINION_OTEL_HEADERS_FILE: /run/secrets/otel_headers
```

## Worker: flags, environment and the service

The same keys exist on every Worker as flags, variables and config-file keys:

```sh
minion worker up --syslog on --syslog-endpoint tls://logs.example.com:6514 --syslog-level warn
minion worker up --otel on --otel-endpoint https://otel.example.com --otel-headers-path /home/me/.config/minion/otel-headers
```

`worker up` saves them in the Worker's config file like every other setting, so the installed service (systemd, launchd, Windows service) uses them; the header file stays where it is and only its path is saved (a relative path is saved absolute). Before it saves anything or touches the service, `worker up` checks the sinks as the service will see them: the service does not see `OTEL_EXPORTER_OTLP_*` variables of your shell, so use `--otel-endpoint`. The file must be a regular file of the Worker's user that nobody else can read (mode 0600 on Linux and macOS). `minion worker config set otel_level debug` changes one setting; restart the Worker to apply it. A sink setting that does not validate does not stop the Worker: both sinks stay off and `minion worker status` and the Worker's log name the setting. `worker up` refuses such a setting before it saves it, and checks the header and key files with the Worker's own rules (a regular file of the service's account, not a link, mode 0600); a relative path already in the config file is refused.

## Worker traffic log

`worker_traffic_log=metadata` writes one record per frame that the Hub and a Worker exchange on their streams: `op` (Hub to Worker requests and results), `ca` (Worker to Hub calls) and `ev` (events and pipe turns). The Hub and each Worker have their own setting: on the Hub it covers every Worker (or those listed in `worker_traffic_log_workers`, by id or name; a name that contains a comma is written in double quotes, and a list that names no Worker is refused), on a Worker its own connection. Turn it on where you need it; the two are independent.

A record never holds a frame body (no arguments, no screen, no message text). It has:

| Field | Meaning |
| --- | --- |
| `direction` | Hub: `hub->worker` or `worker->hub`; Worker: `sent` or `received` |
| `worker_id`, `worker` | the Worker (Hub only) |
| `stream` | `op`, `ca` or `ev` |
| `frame_type` | `op.request`, `op.progress`, `op.result`, `error`, `event`, `turn`, ... |
| `op`, `request_id` | of the request, also on its progress and its result |
| `bytes` | the frame on the wire: 4-byte length and JSON body |
| `duration_ms`, `outcome` | on a result or an error: the time since the request and the outcome (`ok`, `delivered`, ...) or the error code |

```text
{"time":"2026-11-19T10:02:11.483Z","level":"INFO","msg":"worker traffic","component":"traffic","direction":"hub->worker","worker_id":"0193...","worker":"pi","stream":"op","frame_type":"op.request","bytes":212,"op":"session_snapshot","request_id":"0193..."}
{"time":"2026-11-19T10:02:11.531Z","level":"INFO","msg":"worker traffic","component":"traffic","direction":"worker->hub","worker_id":"0193...","worker":"pi","stream":"op","frame_type":"op.result","bytes":4180,"op":"session_snapshot","request_id":"0193...","duration_ms":48,"outcome":"ok"}
```

`worker_traffic_log_to` lists where the records go: `local` (standard error, the default), `syslog`, `otel`; each must be on. The records have the fixed level `info`, whatever `log_level` and the sink levels say, and never go to the Worker's in-memory log (which the Hub can read). They are written by a goroutine of their own through a queue of 4096 records: a full queue drops the newest record (the stream it describes is never slowed down). The handshake and the pairing are not framed and never appear. The levels `metadata` and, in a later release, `payload` (with the frame bodies, behind the compliance gate) are the only planned ones; `payload` is not accepted yet.

On the Hub the setting is live (Log export section). On a Worker it is a flag, variable or config-file key like the sinks: `minion worker up --worker-traffic-log metadata --worker-traffic-log-to local,otel`. A destination that is off is refused when you save it (Hub) or by `worker up`; a Worker that meets one at start keeps running with the traffic log off and says so.

## Subscription usage metrics

With **OpenTelemetry** enabled on the Hub and a usable metrics endpoint, the default `otel_metrics=auto` publishes subscription usage. It sends OTLP over HTTP to `/v1/metrics` using the existing destination, headers and trust. Explicit `off` keeps metrics disabled. A logs-only URL without a metrics destination cannot receive these metrics. `basic` and `detailed` add Worker traffic. Session content and compliance are independent settings.

The default export interval is 60 seconds. To export every five minutes, set `OTEL_METRIC_EXPORT_INTERVAL=300000` for the Hub process. This changes how often the exporter samples stored data. It makes no provider requests, spends no quota and requires no open browser. The Hub normally queries a native subscription about every five minutes, subject to eligibility and provider limits. Several exports can therefore describe one measurement.

The Hub uses SQLite. It retains a bounded set of comparable samples for the preceding 24 hours and the current allowance cycle. For longer trends, route the collector's metrics pipeline to persistent storage and configure retention there. The [example receiver](../examples/otelcol-minion.yaml) prints data for validation. It does not retain historical series or backfill missed exports.

### Find an account in your metrics backend

1. As a Hub administrator, open **Usage → Subscriptions → Details → OpenTelemetry series**. The same disclosure is available in **Accounts** while export is active.
2. Copy the account key and a specific allowance key. Use those values to filter `minion.usage.account` and `minion.usage.window`. The authenticated `usage_list` account response exposes these as `metric_account` and `window_insights[i].metric_window` to administrators acting as themselves with full authority.
3. Plot `minion.usage.consumed` and `minion.usage.expected` together, then plot `minion.usage.budget_gap` around a zero line. For a forecast six hours ahead select `minion.usage.hours=6`. Use `minion.usage.reset_forecast_consumed` for the forecast immediately before reset. Keep `minion.usage.evidence` separate when comparing a measured series with an estimate.
4. Use `reading_age` and `native_check_age` to check freshness. A reset begins a new budget period. Do not sum percentages over time, across accounts, or between a general allowance and its model-specific sublimit.

The Hub derives the opaque keys from a dedicated secret unique to that Hub. An alias edit or ordinary reset leaves them stable. The exporter uses bounded provider and scope categories. Unknown or model-specific labels use `other` and remain distinguishable by their opaque keys. Usage labels exclude account names, addresses, Worker identifiers, session and model names, paths, prompts and credentials. Access to the metrics backend still exposes utilization patterns.

All instruments below are gauges with prefix `minion.usage.`. Data can be absent when inputs are missing. An omitted series does not imply zero consumption.

| Gauge suffix | Unit and meaning |
| --- | --- |
| `consumed`, `free` | Percent used and remaining at the recorded observation |
| `expected`, `budget_gap`, `relative_rate` | Even budget in percent, signed percentage points from that budget and signed relative percent faster or slower |
| `elapsed`, `week_elapsed` | Percent of the interval elapsed at export, with a separate series for the seven-day marker |
| `window_duration`, `reset_in` | Length of the interval and time to reset in seconds |
| `reading_age`, `native_check_age` | Seconds since measurement and since the matching native reply |
| `forecast_consumed`, `forecast_risk` | Predicted percent used in 6, 12 or 24 hours. Risk 1 means green, 2 amber and 3 red. A reset at or before a horizon suppresses its projection |
| `reset_forecast_consumed`, `reset_forecast_demand` | Projected percent used immediately before reset at the recent six-hour rate, using a shorter qualifying interval when needed. Consumption stops at 100%, and uncapped demand can exceed it |
| `reset_forecast_risk`, `reset_forecast_coverage` | Exhaustion risk at reset (1 green, 3 red) and the actual seconds between readings used in the estimate. An exhausted allowance with no qualifying pair reports 100% and red. Demand and coverage are omitted. An estimate from the average since the allowance started has one reading, so it reports no coverage |
| `lookback_consumed`, `lookback_expected`, `lookback_budget_gap` | Points spent, budgeted and ahead or behind over the actual interval for a 1, 6, 12 or 24 hour comparison |
| `lookback_relative_rate`, `lookback_coverage` | Change against the interval's budget in percent and the actual time between observations in seconds |
| `lookback_compared_age` | Seconds since an earlier native check that returned the same balance. Actual spending remains unknown |

`measured` uses the original observation. `if_unchanged` assumes the returned balances were current when checked. `native_reported` uses qualifying native replies to establish the comparison. Reset forecasts carry the selected evidence and omit `minion.usage.hours`. [Budget calculation examples](usage.md#read-your-budget-at-a-glance)

Each collection evaluates up to 128 distinct recent subscription candidates from approved Workers with a potentially usable allowance and up to 32 allowances per account. The same source and cycle rules as the dashboard still apply. The snapshot has a two-second read budget. A failed read omits usage from that collection.

## Worker traffic metrics

With `otel_metrics=basic` or `detailed`, the Hub also sends Worker traffic metrics through the same endpoint and interval. Workers do not send these metrics.

Bytes are counted at two exact layers:

| Layer | Where | Includes | Excludes |
| --- | --- | --- | --- |
| L1 WebSocket payload (`minion.worker.ws.io`) | the connection of each Worker WebSocket, from the upgrade to the close | the binary WebSocket message payloads: the sealed secure-channel records that carry the streams, the handshake included | WebSocket frame headers, TLS records, TCP/IP, the HTTP upgrade request |
| L3 application frames (`minion.worker.frame.io`, `minion.worker.frame.count`) | every frame of the `op`, `ca` and `ev` streams | the 4-byte length and the JSON body | stream headers and window updates, keepalive pings |

| Level | Instruments | Attributes |
| --- | --- | --- |
| `auto` (default) | subscription metrics only when configured | see above |
| `off` | none | |
| `basic` | `minion.worker.connection.opened` and `.closed` (each accepted WebSocket; closed has `minion.connection.end` = `handshake_failed` or `ended`), `minion.worker.online` (gauge: Workers online), `minion.worker.ws.io` (By, L1), `minion.worker.frame.io` (By, L3), `minion.worker.frame.count`, `minion.worker.op.count` (ops the Hub sent to Workers), `minion.worker.call.count` (Worker to Hub calls), `minion.worker.stream.admission` (streams admitted to or refused from the `call` and `event` lanes), `minion.pipe.turn.ingest` (pipe turns accepted, busy or rejected) | `network.io.direction` (`receive`, `transmit`), `minion.stream.kind`, `minion.op` (an op of the catalog, else `other`), `minion.outcome` (outcomes and error codes, else `other`), `minion.connection.authenticated` (L1: false for the bytes before the handshake identified the Worker), `minion.lane`, `minion.admission`. No Worker attribute: the series are Hub-wide |
| `detailed` | `basic`, plus `minion.worker.connection.duration` and `minion.worker.op.duration` (histograms, seconds) | `basic` plus `minion.worker.id` on the byte, frame and op instruments (authenticated bytes only); on the per-Worker op series `minion.outcome` is a class (`ok`, `unknown`, `error`) and `minion.op` is an op the Hub sends to Workers, so that 500 Workers stay within the series budget |

Cardinality: `basic` is bounded by the op catalog and the outcomes, whatever the number of Workers. `detailed` adds one set of series per Worker; it is meant for tens to hundreds of Workers. The first 500 Workers seen get their own series; further Workers are counted together with `otel.metric.overflow=true` (the OpenTelemetry overflow attribute). A change of the endpoint or the credential starts a new pipeline and drops what the old one had not exported; a change between `basic` and `detailed` does the same, so that after a change to `basic` no export carries a Worker id or a detailed histogram any more. Each instrument keeps up to 100,000 series, so the supported 500 Workers keep their own series on every stream kind, direction, op and outcome.

## Compliance monitoring

Compliance monitoring sends what people and programs do in sessions **through the Hub** to the [OpenTelemetry sink](#opentelemetry) as log events named `minion.session.*`. It is **off by default**. It is one Hub setting, `compliance_monitoring`, in the Log export section of the settings page, changed like every other setting (Hub-wide administrators only, recorded in the audit log).

| Value | Records |
| --- | --- |
| `off` | nothing |
| `actions` | `minion.session.action`: who (kind of caller, user, "acting as" admin, API key, source Worker), which Worker and session, which operation, the outcome. No content. |
| `output` | `actions` plus `minion.session.output`: the screen text of `session_snapshot` and `session_capture`, and the **received** turns that `pipe_read` and `pipe_wait` returned (never turns withheld from an untrusted source: the action record counts them). |
| `full` | `output` plus `minion.session.input`: the text, keys, answers, tasks and the directory and program of a new session that were submitted through Minion, and the text of pipe messages sent. Input is recorded when the send happens and only when the Worker reported it `delivered` or `partial`: a refused, undelivered or `unknown` one has its action record only. History reads (`pipe_read`) export received turns only, never sent text, so a collector outage cannot be repaired by reading a conversation again. Residual case: if a Worker answers a retry from its own cache (the Hub stopped after delivery and retried with the same request id and other text), the answer looks delivered and that retry's text is recorded though the Worker did not receive it. |

It can also be set by the environment (`MINION_COMPLIANCE_MONITORING`), like every Hub setting: that is the deployer's decision. The Hub logs it at start and Administration > Diagnostics shows "set by the environment". It needs the OpenTelemetry sink to be on, and its endpoint to be `https://` or `http://` to localhost: the setting is refused otherwise. It uses that sink's endpoint, headers, trust and level, so a later change of those changes where the events go (the old queue is dropped, nothing queued for an old endpoint is sent to a new one). The events are `INFO` and follow `otel_level`: with `warn` or `error` they are not sent, and Administration > Diagnostics and `hub_diagnostics` say so next to the sink. They go to the OTLP sink only, never to standard error, the in-memory log or syslog. A sink that is off, invalid or stalled never blocks a session: events wait in the sink's bounded queue (1024 records) and the newest are dropped when it is full (counted as `queue_full` in the sink status). A text longer than 8 KiB is split into events with `minion.observation.id`, `minion.chunk.index` and `minion.chunk.count`, so a lost piece is visible.

### What is captured, and what is not

- Captured: terminal operations that pass the Hub's Worker router (the browser, the `minion` command line, MCP, API keys, and session-control calls from other Workers), and the Hub's pipe broker. Calls that were refused (not allowed, a Worker that is not user-managed) are not recorded. The record is the request as submitted and the outcome the call returned; a retry is simply another record.
- The content of a Worker that is not user-managed (the switch "People and API keys" on Access) is never recorded; its action records are.
- **Not captured:** text typed in a local terminal or tmux, calls a Worker executes only on its own local socket, and screens nobody read through the Hub. Repeated reads can record the same screen or turn more than once.
- A program that does not echo (a password prompt) keeps what is typed there off the screen, so it stays out of `output`. But text that is **sent through Minion is recorded as sent** at `full`: a password pasted into a prompt is in the input event. Minion cannot tell a secret from other text: Claude and Codex do not mark theirs.

### Masking

Before text is split and queued the Hub masks **Minion's own secret formats** (API keys `mn_`, invitation keys `mnk_`, join tokens `mnj1-`, pairing codes, URL credentials and queries), as for every log record. A secret that a terminal wrapped over two rows, or that was typed key by key (`send_keys`), is found too: such text is joined before it is masked. It does not guess anything else. String attributes (session name, outcome) are masked and cut at 256 bytes. An endpoint on this host is reached without a proxy. For patterns of your site (passwords, internal tokens) use the Collector: its `transform` processor (OTTL `replace_pattern` on the log body) and `redaction` processor (`blocked_values`), as in [`docs/examples/otelcol-minion.yaml`](../examples/otelcol-minion.yaml), applied to events whose name starts with `minion.session.`.

### Notice

While it is on, session pages show a banner, every API response carries the header `Minion-Monitoring: <level>`, and `minion` commands and MCP print one line to standard error. This is information only: nothing asks for acknowledgement and nothing is refused. An open page keeps the banner it was loaded with.

## Status and problems

- **Hub**: Administration > Diagnostics and the Log export section of Hub settings show the effective state of each sink; `minion hub_diagnostics` lists it as `sinks`: name, on or off, destination (scheme, host and port only), level, a generation number that grows with each change, last success, last error, queued, sent, and the number of records dropped by reason (`queue_full`, `write_failed`, `export_failed`, `reconfigure`, `shutdown`).
- **Worker**: `minion worker status` shows one line per sink, `--json` the same fields under `log_sinks`.
- A sink that cannot reach its server reports it on standard error only, at most once a minute per kind of problem (with the number of suppressed repeats), never to a remote sink.
- On stop, the Hub gives its sinks up to 3 seconds and a Worker up to 2 seconds to send what is queued; what is left is dropped and the counts are written once to standard error.

## A collector example

[`docs/examples/otelcol-minion.yaml`](../examples/otelcol-minion.yaml) is a configuration for the OpenTelemetry Collector (contrib distribution) that receives OTLP/HTTP on port 4318 and RFC 5424 syslog over TCP with octet counting on port 6514 (TLS commented out), masks bearer tokens and passwords in bodies (`transform`, OTTL `replace_pattern`) and attributes (`redaction`, `blocked_values`), and prints what arrives (`debug` exporter):

```sh
docker run --rm -p 4318:4318 -p 6514:6514 -v "$PWD/docs/examples/otelcol-minion.yaml:/etc/otelcol-contrib/config.yaml:ro" otel/opentelemetry-collector-contrib:0.165.0
```

Point Minion at it with `otel_endpoint=http://<host>:4318` and `syslog_endpoint=tcp://<host>:6514`.

## Settings reference

H = Hub (environment, then the panel; live), W = Worker (flag, then environment, then config file; at restart).

| Key | Where | Values | Default |
| --- | --- | --- | --- |
| `syslog` | H, W | `off`, `on` | `off` |
| `syslog_endpoint` | H, W | `udp://host:port`, `tcp://host:port`, `tls://host:port` | none (needed when on) |
| `syslog_level` | H, W | `debug`, `info`, `warn`, `error` | `info` |
| `syslog_max_bytes` | H, W | 480 to 65000 | 2048 |
| `syslog_ca_file` (`MINION_SYSLOG_CA_PATH`) | H, W | PEM file | system roots |
| `syslog_client_cert_file`, `syslog_client_key_file` (`MINION_SYSLOG_CLIENT_CERT_PATH`, `MINION_SYSLOG_CLIENT_KEY_PATH`) | H, W | PEM files, key mode 0600 | none |
| `otel` | H, W | `off`, `on` | `off` |
| `otel_endpoint` | H, W | OTLP/HTTP base URL | none; then `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`, `OTEL_EXPORTER_OTLP_ENDPOINT` |
| `otel_level` | H, W | `debug`, `info`, `warn`, `error` | `info` |
| `otel_headers` | H | secret, `Name: value` lines (`MINION_OTEL_HEADERS_FILE`) | none |
| `otel_headers_path` | W | path of a 0600 file with `Name: value` lines | none |
| `otel_ca_file`, `otel_client_cert_file`, `otel_client_key_file` (`MINION_OTEL_CA_PATH`, `MINION_OTEL_CLIENT_CERT_PATH`, `MINION_OTEL_CLIENT_KEY_PATH`) | H, W | PEM files, key mode 0600 | system roots / none |
| `worker_traffic_log` | H, W | `off`, `metadata` | `off` |
| `worker_traffic_log_to` | H, W | comma list of `local`, `syslog`, `otel` | `local` |
| `worker_traffic_log_workers` | H | comma list of Worker ids or names (a name with a comma in double quotes) | empty: all |
| `otel_metrics` | H | `auto`, `off`, `basic`, `detailed` | `auto` |
| `compliance_monitoring` | H | `off`, `actions`, `output`, `full` | `off` |

Fixed: facility `local0`; OTLP timeout 5 s and gzip; the queue and batch sizes above.
