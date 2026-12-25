# NVIDIA GPU monitoring

Tamigo can display usage, memory and temperature per GPU through the same SSH connection as CPU and RAM. Missing values stay unknown. A utilization sample of zero says nothing about ownership. Check the explicit lease reported by [Workloads](workloads.md) before arranging a handoff.

## Choosing a source

Paths below refer to the remote SSH account. Tamigo only reads these files. It never creates them, installs a daemon or edits a training script.

1. A `~/.config/tamigo/gpu-disabled` file disables both cached and live GPU reads. This is useful on sensitive Linux compute hosts.
2. If `~/.config/tamigo/gpu.csv` is present, both summary and full views use this file. Even a stale or malformed file suppresses live queries.
3. On WSL, live queries require an explicit `~/.config/tamigo/gpu-live` file. Tamigo checks WSL environment variables, the kernel release and WSL device and library paths. Keep live queries off during training or evaluation.
4. Other Linux hosts with `nvidia-smi` and `timeout` use a six-field CSV query for summaries and NVIDIA XML for full samples. Both share a cache. The CLI is limited to one second with a one-second kill grace period. Hosts without these commands can still use the file source.

## Publishing a cache

An existing collector can export one CSV record per GPU, with no header. The columns in order are UUID, model, utilization percent, used memory in MiB, total memory in MiB and temperature in °C. For example, this file contains two devices.

```csv
GPU-0001,NVIDIA RTX 5060,78,5231,8192,61
GPU-0002,NVIDIA RTX 3050 Ti,0,212,4096,N/A
```

Write complete snapshots atomically. Use distinct stable device IDs. Files are limited to 16 KiB and 64 records. The file modification time is the sample time, so keep host clocks aligned and only update the file on a new reading. Use `N/A` for unavailable numbers. There is no need to poll the driver twice or add work to a training loop.

## Refresh and failures

On a monitor refresh Tamigo checks GPU telemetry every 15 seconds per active host collector. Opening the full inspector can trigger one extra refresh per minute to load XML details. An absent GPU backs off for five minutes. An errored probe backs off for 30 seconds and marks any prior sample stale. Samples older than 45 seconds also become stale. After a full refresh, summary samples for the same device UUIDs retain the CUDA and VBIOS versions. Dynamic fields such as fan speed are shown only on samples that include them.

Workloads and NVIDIA checks run alongside core metrics under a shared 1.5-second budget. This deadline bounds the extra wait for both probes together. The core SSH command retains its normal independent timeout.
