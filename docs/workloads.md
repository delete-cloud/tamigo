# Workloads

Tamigo can show training, evaluation and batch progress alongside a host's hardware metrics. A job can run on a CPU-only host. GPU use, process names and loaded memory alone never establish progress, success or permission to use a GPU.

## Opt in on a monitored host

Use the SSH account's home directory on Linux, WSL or macOS. Tamigo only checks `$HOME/.config/tamigo/workloads/` during metrics collection. With no such directory, there are no job files to read. No agent, trainer change or background service is required.

Create a separate directory per run when setting up a future job. Point the links at existing **regular files** written by that job. The examples use fictitious absolute paths. Prefer links to files over links to whole experiment trees. Maintain the directory under the SSH user's control and avoid linking to files containing secrets. File tails travel over SSH to Tamigo. Job labels, phases, ownership and measurements can be visible to authorized MCP clients.

### PPO training

```sh
job="$HOME/.config/tamigo/workloads/r6-s0"
mkdir -p "$job"
ln -s /runs/r6-s0/metrics.jsonl "$job/metrics.jsonl"
printf '%s\n' '{"name":"Round 6","phase":"S0","total":23200000}' > "$job/metadata.json"
```

Set `total` to the **absolute target** on the same scale as `samples_total`. For example, a checkpoint at 19.2M followed by 4M samples has a target of 23.2M. Omit the target to hide the ETA. No new data needs to be added to the training loop.

Each complete JSON line uses the following fields. All timestamps in this document are numeric Unix seconds, optionally fractional. The examples are historical.

```json
{"samples_total":19240000,"loop_sps":400,"wall_ts":1798107024.18,"vram_smi_mib":5590}
```

`samples_total` and `wall_ts` are required. `loop_sps` measures end-to-end samples per second. `vram_smi_mib` contributes to the observed peak. A valid metrics stream takes precedence over evaluation counts. A separate `status.json` can report a final state and lease.

### Serial or paired evaluation

```sh
job="$HOME/.config/tamigo/workloads/a10"
mkdir -p "$job"
ln -s /runs/a10/status.json "$job/status.json"
ln -s /runs/a10/progress.json "$job/progress.json"
printf '%s\n' '{"name":"A10","kind":"evaluation"}' > "$job/metadata.json"
```

A controller can periodically refresh `status.json` while a worker replaces `progress.json` after each valid result.

```json
{"state":"running","tag":"v22","model_start":1798106000,"at":1798107025,"peak_mib":2002}
```

```json
{"model":"v22","valid":120,"total":2500,"at":1798107024}
```

Tamigo displays the current model's `valid` out of `total` games. The alternate format with `mode` and `model` in both files also works. Mismatched models, modes and progress before `model_start` are ignored. Keep the phase dynamic for multi-model runs. The first rate can use the average since `model_start`. Later advances use the change in count divided by the change in progress timestamps within the same phase. Without a starting time, the first two different counts establish a rate. A single `progress.json` also works, but cannot declare a terminal state.

### Other jobs

A single `status.json` can supply all job telemetry. Write an updated snapshot by atomic replacement when possible. For example, a batch processing 500 items could publish the following record.

```json
{"state":"running","phase":"Indexing","done":50,"total":500,"at":1798107025,"last_progress_at":1798107020,"rate":2,"lease":"held","owner":"worker-a"}
```

### Release receipts

A run directory may also contain a `release.json` file or symlink to that run's existing receipt. Keep it separate from `status.json` so the job's own result remains visible.

```json
{"released":true,"at":1798107030.25,"lock_ok":true}
```

Tamigo accepts a JSON boolean `released: true` with a positive Unix timestamp no later than the current time. If present, `lock_ok` must also be true. A newer heartbeat, progress sample, model start or lease takes precedence. A tie with a running job or a held lease also blocks release. After five minutes the receipt's lease expires to unknown. False, missing and invalid flags cannot grant a release. A power-management release, idle GPU or process count alone carries no GPU handoff information.

The receipt applies only to its own run. A newer valid receipt clears a running indication and ETA, leaving the outcome unknown unless the job reports it separately. A receipt alone, even if linked as `status.json`, never reports success or a running job. Check the next owner's assignment before starting any work.

## Field and freshness rules

- Optional `metadata.json` accepts a display `name` (defaults to directory ID), `kind` (`training`, `evaluation`, `task`), fixed `phase`, and target `total`. A fixed phase overrides the dynamic phase. A separate owner can publish `lease`, `owner` and `lease_at` together in this file.
- `status.json` accepts `state`, heartbeat `at`, `phase`, `mode`, `tag` or `model`, `model_start`, `peak_mib`, `last_progress_at`, `lease`, `owner`, and all progress fields. The optional `progress.json` takes precedence for counts. It accepts `valid` or `done`, `total`, `at`, `model`, `mode` and `rate` in units per second. Use non-negative JSON integers for `valid`, `done`, `samples_total` and `total`. Write `12` exactly. A fractional representation such as `12.0` or a quoted number invalidates that record. Totals in progress records override metadata. Units are samples, games or items according to kind.
- States include `starting`, `waiting`, `waiting-for-20m`, `running`, `active`, `paused`, `failed` and `interrupted`. Only `done`, `complete` and `completed` explicitly declare success. A missing state with fresh progress implies running. An unrecognized state is unknown. When a configured `status.json` is empty, malformed or oversized, Tamigo can still display available progress but treats the state and lease as unknown.
- Keep the producer and Tamigo device clocks synchronized, especially after WSL resumes from sleep. Tamigo compares timestamps with its local clock. The latest heartbeat or progress timestamp determines freshness. A running or starting job with no update for more than five minutes, or a clock more than one minute ahead, is stale. For a running job with a fresh heartbeat, ten minutes without a known count advance indicates a possible stall. ETA uses remaining units divided by current rate and requires recent progress, a positive rate and a known remaining count. Neither staleness nor a stall terminates a job.
- Only explicit `held` or `released` declarations are recognized. A lease in status is timestamped by `at` and overrides metadata, except a metadata `held` lease whose `lease_at` is later than that `at`. A release receipt cannot override such a renewed hold unless the receipt is newer. A missing, stale or undated declaration is unknown. A release concerns that job alone. Never schedule GPU work solely from this signal.
- Peak memory combines a reported peak with observed samples in the bounded tail and subsequent snapshots while the run remains tracked. It can miss spikes between samples. The trend contains up to 12 recent rates. No history is retained across application restarts.

## Limits and removal

The read-only shell probe requires `sh`, `tail`, `base64` and `tr`. It checks at most eight non-hidden job directories in C locale order. Use 1–64 ASCII letters, digits, underscores, periods or hyphens for each ID. The release receipt is limited to 4 KiB, other JSON documents to 8 KiB each and the metrics tail to 64 KiB. The combined encoded response stays below 1 MiB. Keep each metrics line well below this size. The reader discards a truncated leading line and skips malformed records. It never sources a file, executes a job command or writes to the monitored host.

To stop monitoring a job, move its entry out of the directory. This leaves the source files and the running process untouched. Newly added jobs may take a minute to appear on a previously empty host, depending on the host refresh interval.
