# Rooms

A room is a named group of agents you post to through the daemon. This example seats two Markdown agents, `ada`
the tester and `noah` the reviewer, in the default `public` room and posts to it three ways: a ping, a post the
decision model routes, and a ping that members hand back and forth until `router.max_hops` stops it. Everything
runs offline against the [tokenless](https://github.com/inference-gateway/tokenless) mock scripted in
[`scenarios.yaml`](scenarios.yaml). The mock also answers `POST /v1/decisions` with its built-in decision model
`mock/ollama_cloud/clef:27b`, so routing needs no `ollama_cloud` key. See [Rooms](../../docs/rooms.md) for the
reference.

## Layout

```text
rooms/
├── Taskfile.yml     # one task per step, every command under the demo HOME .home/
├── rooms.yaml       # the router and the public room, copied to .home/.infer/rooms.yaml
├── daemon.yaml      # the daemon binding on 127.0.0.1:52797, copied to .home/.infer/daemon.yaml
└── scenarios.yaml   # what ada and noah answer, matched on "You are <name>" and the post
```

`rooms.yaml` routes on the mock's decision model, offers an unpinged post to at most two members, and stops a
chain of hand-overs after two:

```yaml
router:
  model: mock/ollama_cloud/clef:27b
  min_confidence: 0.5
  max_members: 2
  max_hops: 2
  fallback: top
context_posts: 20
rooms:
  - name: public
    mode: auto
    pickup: offer
    agents:
      - "*"
```

## Run it

Run `task build` first, or point `INFER` at the `infer` on your `PATH`. Then run the whole example in one go:

```bash
task all
```

`task all` seeds the demo HOME, starts `infer daemon` in the background, runs `list`, `ping`, `route` and
`handover`, prints the room with `show`, empties it with `clear`, and stops the daemon. To go step by step, run
`task daemon` in one shell and the tasks below in another.

| Task | What happens |
| --- | --- |
| `task home` | Copies both YAML files into the demo HOME and writes `ada` with `--role tester` and `noah` with `--role reviewer` |
| `task daemon` | Runs `infer daemon` in the foreground with `daemon.binding.enabled` |
| `task list` | `infer rooms list` - the `public` room with its members as `name (role)` |
| `task ping` | `infer rooms post public "@ada say hello to the room"` - the ping reaches ada alone, no model asked |
| `task route` | `infer rooms post public "who can review the login change?"` - nobody is pinged, so the decision model ranks both members |
| `task handover` | `infer rooms post public "@ada start the relay"` - ada pings noah, noah pings ada, and the chain stops at `max_hops` |
| `task show` | `infer rooms show public` - the members, the router settings and the log |
| `task log` | The raw log, `~/.infer/projects/<slug>/rooms/public.jsonl` under the demo HOME |
| `task clear` | `infer rooms clear public` - empties the log |
| `task clean` | Removes the demo HOME |

Each post task waits until the answer it expects lands in the room log, since `rooms post` returns once the post is
routed and the members answer in their own sessions, `room-public-ada` and `room-public-noah`.

### What to expect

`task list`:

```text
╭────────┬──────────────────────────────┬───────────────────────────────╮
│ Name   │ Project                      │ Members                       │
├────────┼──────────────────────────────┼───────────────────────────────┤
│ public │ /path/to/cli/examples/rooms  │ ada (tester), noah (reviewer) │
╰────────┴──────────────────────────────┴───────────────────────────────╯
```

`task ping`, `task route` and `task handover` print where each post went:

```text
Posted to public.
Routed to ada (pinged).
Posted to public.
Offered to ada (0.95), then noah (0.95).
Posted to public.
Routed to ada (pinged).
```

`task show` then prints the log:

```text
│ Author │ Routing             │ Text                                                                     │
├────────┼─────────────────────┼──────────────────────────────────────────────────────────────────────────┤
│ user   │ ada@1               │ @ada say hello to the room                                               │
│ ada    │ -                   │ Hi all, ada here - I write and run the tests.                            │
│ user   │ ada@0.95, noah@0.95 │ who can review the login change?                                         │
│ room   │ -                   │ ada passed it on - offered to noah.                                      │
│ noah   │ -                   │ On it - I will review the login change and post my findings here.        │
│ user   │ ada@1               │ @ada start the relay                                                     │
│ ada    │ noah@1              │ @noah the relay baton is yours.                                          │
│ noah   │ ada@1               │ @ada back to you with the baton.                                         │
│ ada    │ -                   │ @noah the relay baton is yours.                                          │
│ room   │ -                   │ ada pinged @noah, but the post stops here: members handed it on 2 tim... │
```

- **Ping**: `@ada` routes to ada with probability 1 and no decision request.
- **Decision model**: the post pings nobody, so the router asks the decision model one predicate per member. The mock
  answers 0.95 for both, a tie keeps room order, and with `pickup: offer` the post goes to ada first. Ada's scenario
  answers `PASS`, so the room logs `ada passed it on - offered to noah.` and noah takes it. In `task log` the post
  carries the routes with their probability:

  ```text
  {"id":"...","author":"user","text":"who can review the login change?",
   "routes":[{"member":"ada","probability":0.95},{"member":"noah","probability":0.95}], ...}
  ```

  Add a `decisions:` rule to `scenarios.yaml` with a `match` on the post and a `probability` to change what the mock
  answers.
- **Hand-over**: ada's answer (hop 1) pings noah, and noah's answer (hop 2) pings ada back. Ada's second answer is
  hop 3, past `max_hops: 2`, so it is logged but its ping reaches nobody, and the room notes `ada pinged @noah, but
  the post stops here: members handed it on 2 times, the most rooms.router.max_hops allows.`

## Use a real model

Drop `INFER_GATEWAY_MOCK`, `INFER_GATEWAY_MOCK_SCENARIOS` and `INFER_AGENT_MODEL` from `MOCK_ENV` in the Taskfile, and
set `router.model` back to `ollama_cloud/clef:27b` with an `ollama_cloud` key in `.env`. The members then answer with
the agent model and the decision model scores each member on its description.
