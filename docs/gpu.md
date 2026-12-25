# NVIDIA GPU monitoring

Tamigo can display usage, memory and temperature per GPU through the same SSH connection as CPU and RAM. Missing values stay unknown. A utilization sample of zero says nothing about ownership. Check the explicit lease reported by [Workloads](workloads.md) before arranging a handoff.

## Choosing a source

Paths below refer to the remote SSH account. Tamigo only reads these files. It never creates them, installs a daemon or edits a training script.

1. A `~/.config/tamigo/gpu-disabled` file disables both cached and live GPU reads. This is useful on sensitive Linux compute hosts.
2. Both views look for `~/.config/tamigo/gpu.csv`, then `~/.config/tamigo/gpu.json`. The first configured path wins. Even a stale, malformed or unreadable cache or a broken symlink suppresses live queries.
3. On WSL, live queries require an explicit `~/.config/tamigo/gpu-live` file. Tamigo checks WSL environment variables, the kernel release and WSL device and library paths. Keep live queries off during training or evaluation.
4. Other Linux hosts with `nvidia-smi` and `timeout` use a six-field CSV query for summaries and NVIDIA XML for full samples. Both share a cache. The CLI is limited to one second with a one-second kill grace period. Hosts without these commands can still use the file source.

## Publishing a cache

An existing collector can export one CSV record per GPU, with no header. The columns in order are UUID, model, utilization percent, used memory in MiB, total memory in MiB and temperature in °C. For example, this file contains two devices.

```csv
GPU-0001,NVIDIA RTX 5060,78,5231,8192,61
GPU-0002,NVIDIA RTX 3050 Ti,0,212,4096,N/A
```

Write complete snapshots atomically. Use distinct stable device IDs. Files are limited to 16 KiB and 64 records. The file modification time is the sample time, so keep host clocks aligned and only update the file on a new reading. Use `N/A` for unavailable numbers. There is no need to poll the driver twice or add work to a training loop.

## Reusing an existing training or evaluation cache

You can link an existing single-device file to one of the cache paths above. Only link files you trust. The bounded file contents travel over SSH. Tamigo uses the embedded Unix timestamp in seconds for both formats. Copying an old file leaves its samples stale. Both formats omit the device ID, model and temperature.

### Memory history in `gpu.csv`

The first line must match the following header. Tamigo reads a short prefix and the last 16 KiB, using the latest newline-terminated sample. LF and CRLF both work. A partial final line waits for the next refresh.

```csv
stage,ts,total_minus_free,free,reserved,used_v2
m20,1798205023.350862,3235.078125,4915.921875,252.0,2983.078125
```

All memory values are MiB. Used memory is `total_minus_free`, which already includes the reservation. Total memory is used plus free, 8151 MiB in this example. Utilization stays unknown. Stages never become device names.

### Evaluation snapshot in `gpu.json`

An evaluation controller's `status.json` can also serve as this cache if it records the current sample with `at`. The size limit is 8 KiB.

```json
{"state":"running","at":1798107025,"model_start":1798106000,"gpu":{"util":0,"used":212,"total":4096}}
```

`used` and `total` are MiB. Omit `util` when percent utilization is unknown. Zero is a real measurement. When present, `state` must be `running` and `at` must be later than `model_start`. This excludes transition records that can carry over an earlier reading. Only use this layout if the producer refreshes the GPU reading with the timestamp.

## Refresh and failures

On a monitor refresh Tamigo checks GPU telemetry every 15 seconds per active host collector. Opening the full inspector can trigger one extra refresh per minute to load XML details. An absent GPU backs off for five minutes. An errored probe backs off for 30 seconds and marks any prior sample stale. Samples older than 45 seconds also become stale. After a full refresh, summary samples for the same device UUIDs retain the CUDA and VBIOS versions. Dynamic fields such as fan speed are shown only on samples that include them.

Workloads and NVIDIA checks run alongside core metrics under a shared 1.5-second budget. This deadline bounds the extra wait for both probes together. The core SSH command retains its normal independent timeout.
