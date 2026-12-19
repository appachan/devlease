---
description: Read when acquire keeps waiting, when release or renew says "lease not found", when a device fails to boot, when WDA does not respond, or after resuming a Claude Code session.
---

# Troubleshooting

## acquire keeps waiting: "devices are already running"

devlease does not boot another device while `max_running` devices of the platform are already running on this Mac (2 per platform by default).
The count includes devices that are not registered and devices booted by hand, because they use memory too.

The message lists the counted devices by AVD name or simulator UDID.
`devlease status` shows who holds the registered ones. Devices that are not registered appear only in the message.

- devlease does not wait for a device that it booted and nobody holds. It stops that device and boots yours, so every counted device is held by someone or was booted by hand.
- devlease never stops a device booted by hand. Stop it yourself only if you booted it.
- To allow more devices, raise `max_running` in `~/.config/devlease/config.yaml`.

## "lease not found"

The lease was reclaimed: devlease ended it because its owner process exited or it expired (`lease_ttl`).
Resuming a Claude Code session starts a new `claude` process, so leases taken before the resume are reclaimed.

Lease a device again with `devlease acquire`. If the device your session held just before is free, it is leased to you first.

## A device does not boot

- Android: the emulator output is in `~/.local/state/devlease/logs/emulator-<AVD name>.log`.
- If the AVD is reported as not found, check that `android.avd_home` in the config points to the directory that holds your AVDs.
- iOS: run `xcrun simctl bootstatus <UDID> -b` by hand and check the error.

## WDA does not respond

- The xcodebuild output is in `~/.local/state/devlease/logs/wda-<port>.log`.
- After updating WDA, rebuild it with `devlease wda build`.
- If all WDA ports are reported as in use, widen `ios.wda_port_range` in the config.

## State file

Leases are recorded in `~/.local/state/devlease/leases.json`. Do not edit it by hand.
