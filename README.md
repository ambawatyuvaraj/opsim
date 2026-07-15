# ∞ opsim

A DevOps flight simulator you run on your own laptop. You join a fictional company, get handed
a pager and a broken production system, and fix real incidents against real infrastructure while
a clock ticks in the background.

Nothing here is faked. When a scenario says checkout is down, a real Kubernetes deployment is
really crash-looping, and `kubectl get pods` shows it. You fix it with a real terminal, real
`git`, real `kubectl`. Your grade is the outcome: whether the service recovered, how long it took,
and whether you committed the fix so it stays fixed. The exact commands you ran do not matter.

![The shift board](docs/img/shift-board.png)

## Why it is different

Most "learn DevOps" tools give you a sandbox and a checklist. Real on-call is not a checklist. A
ticket tells you the symptom, not the cause. Several systems are involved. Your fix has side
effects. And the world keeps moving whether or not you are watching.

opsim models that. A background simulation runs on its own clock: certificates expire, disks fill
up, and a root cause you only patched instead of fixing comes back a few days later. The
simulation never fakes anything. A controller watches the sim clock and, at the planted moment,
swaps the real secret or writes the real bytes, so the real system actually breaks. The clock
runs fast while you are away and slows down once you are in the middle of an incident.

## What you need

- Docker with Compose v2 (both `docker` and `docker compose version` should work).
- git.
- Linux or macOS, and roughly 8 GB of free RAM.

That is the whole list. Kubernetes, kind, and kubectl run inside the container, so you do not
install them. Everything binds to 127.0.0.1, nothing is exposed to your network, and no cloud
account or API key is required.

## Get it running

```sh
git clone https://github.com/ambawatyuvaraj/opsim.git
cd opsim
./install.sh      # puts the `opsim` command in ~/.local/bin and builds the images
opsim up          # starts everything and opens the console
```

The first run pulls base images and takes a few minutes. When it is ready the console is at
http://127.0.0.1:5173. If your shell cannot find `opsim` afterward, add `~/.local/bin` to your
PATH, or just run `./bin/opsim up` from the repo.

## Working a shift

Pick a practice area, then a ticket, and hit **Start shift**. opsim provisions a fresh Kubernetes
cluster, a Git repo, monitoring, and a jump box for you, which takes a minute or two. Then you get
the console:

![The incident console](docs/img/workspace.png)

- **Queue** is your ticket. It describes what users see, not what is wrong.
- **Topology** shows the live state of the workload. Here `checkout` is at 0/2, crash-looping.
- **Terminal** is a real shell with `kubectl`, `git`, and `helm`. This is where you work.
- **Files** is the scenario's Git repo, editable in the browser.
- **Telemetry** runs PromQL and LogQL against the cluster's real Prometheus and Loki.
- **Incident, Hints, Comms** cover the page itself, a mentor that reacts to where you are stuck,
  and team chatter that lands on the sim clock.
- **Outcome vector** is your live score: availability, time to recover, error budget, and whether
  you committed the fix.

Fix the root cause, then commit it to the repo. A live patch you never commit scores lower and can
come back later. When you are done, **End shift** opens a review with your score, a transcript of
what you did, and notes from the scenario author. If you would rather use your own terminal,
`opsim shell` drops you into the same environment and `opsim kubeconfig` points your local
`kubectl` at the cluster.

## Starting and stopping things

Top-right of the console there is a **System** menu:

![System menu](docs/img/system-control.png)

**Tear down all sim infrastructure** wipes every scenario's cluster and containers to free up
memory. It ends your sessions but leaves the platform running. **Open platform control** takes you
to a separate page that starts and stops the whole platform.

That platform page is separate on purpose. The console is served by the platform, so it cannot
switch off the server it runs on. The control panel is its own small process that keeps running
after the platform goes down, which is the only way a Stop button can also give you a Start button:

![Platform control](docs/img/platform-control.png)

From the terminal:

| Command | What it does |
| --- | --- |
| `opsim up` | Start the platform and the control panel, open the console |
| `opsim down` | Stop the platform (scenario clusters keep running until you tear them down) |
| `opsim status` | Show service health |
| `opsim panel` | Open the start/stop control panel at 127.0.0.1:8090 |
| `opsim shell` | Shell into the active session |
| `opsim kubeconfig` | Export a kubeconfig for the scenario cluster |
| `opsim logs` | Follow the API logs |

Nothing survives a reboot on its own. After you restart the machine, run `opsim up` again.

## The AI mentor (optional)

Out of the box the mentor uses built-in hints that react to your progress. If you run Ollama
locally, `opsim up` finds it and uses it for a smarter mentor. You can also point at any
OpenAI-compatible endpoint with `OPSIM_MENTOR_URL` and `OPSIM_MENTOR_MODEL`. The API log says
which one it picked at startup.

## Ports

All on 127.0.0.1: console 5173, API 8081, platform control 8090, Gitea 3000, registry 5000,
Postgres 5433.

## When something is off

- The console will not load, or says the API is unreachable. Wait a minute on the first boot,
  then check `opsim status` and `opsim logs`.
- "Open platform control" says the panel is not running. Run `opsim panel`.
- Scenarios get slow after a long session. kind is heavy on inotify watches; raise the limit with
  `sudo sysctl fs.inotify.max_user_instances=1024` and tear down idle infrastructure from the
  System menu. A reboot clears everything.
- A port is already taken. Stop whatever is using it, or `opsim down` a previous run.
- Start over. Run `opsim down`, then `kind delete clusters --all`.

## Contributing

The design docs live in `docs/`, starting with `MASTER_SPEC.md`. New scenarios follow
`docs/SCENARIO_SPEC.md`, and `CONTRIBUTING.md` has the setup and authoring steps.

## License

Apache-2.0.
