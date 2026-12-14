# SendEmail

The agent writes a report into the session's artifacts dir and mails it to you with the `SendEmail` tool. See
[SendEmail Tool](../../docs/tools-reference.md#sendemail-tool).

The model is a [tokenless](https://github.com/inference-gateway/tokenless) mock scripted in
[`scenarios.yaml`](scenarios.yaml), so the example runs with no API key and no gateway. The mail goes to
[Mailpit](https://mailpit.axllent.org), a local SMTP sink with an inbox UI. You need [Task](https://taskfile.dev),
Docker, `curl` and `jq`.

## How it is wired

- [`tools.yaml`](tools.yaml) is seeded into a demo HOME at `/tmp/infer-send-email`. It turns the tool on with the
  `smtp` provider pointed at Mailpit (`localhost:1025`, `tls: none`) and allows one recipient, `me@example.com`.
- The tasks run from `/tmp/infer-send-email/.infer/report` with `--session-id weekly`. That pins the session
  artifacts dir to `/tmp/infer-send-email/.infer/projects/report/artifacts/weekly/`, a path the scripted model can
  name. A real model reads it from its system prompt.

## Run it

```bash
task up      # start Mailpit and the HTTP sink
task send
task inbox
```

| Task | What happens |
| --- | --- |
| `task send` | In `--mode auto` the model writes `report.md` into the artifacts dir and mails it to `me@example.com` with the report attached |
| `task refused` | The model mails `stranger@example.org`, which is outside `allowed_recipients`, and the call fails without sending |
| `task blocked` | In standard mode `require_approval` (on by default) holds the call, and headless blocks it because nobody can approve |
| `task http` | The `send` scenario through the `http` provider, set by environment alone, then the HTTP sink's log |
| `task inbox` | Lists the messages in Mailpit, or open <http://localhost:8025> |
| `task down` / `task clean` | Stop the sinks / remove the demo HOME |

Each task keeps only the `"role":"tool"` lines of the headless JSON output.

### What to expect

`task send`, then `task inbox`:

```text
{"content":"{\"tool_name\":\"Write\", ... \"file_path\":\"/tmp/infer-send-email/.infer/projects/report/artifacts/weekly/report.md\" ...}", ...}
{"content":"... {\"to\":\"me@example.com\",\"subject\":\"Weekly report\",\"attachments\":1,\"provider\":\"smtp\"} ...", ... "success":true, ...}
{"Subject":"Weekly report","To":["me@example.com"],"Attachments":1}
```

`task refused`:

```text
{"content":"recipient \"stranger@example.org\" is not allowed (tools.send_email.allowed_recipients: me@example.com)","failed":true, ...}
```

`task blocked`:

```text
{"content":"Blocked: SendEmail requires approval and nobody can approve in this session ...","failed":true, ... "rejected":true, ...}
```

## The http provider

The `http` provider posts `{to, subject, text, html, attachments}` as JSON to a mail API. It needs no `tools.yaml`
change, the environment alone switches it. `task http` runs this against the HTTP sink, which echoes each request
into its log:

```bash
export INFER_TOOLS_SEND_EMAIL_PROVIDER=http
export INFER_TOOLS_SEND_EMAIL_HTTP_URL=http://localhost:8090/send
export INFER_TOOLS_SEND_EMAIL_HTTP_BEARER_TOKEN=demo-token
```

The log shows the `Authorization: Bearer demo-token` header and the JSON body with `report.md` base64-encoded under
`attachments`. Point the URL at a real mail API such as AgentMail to deliver for real.
