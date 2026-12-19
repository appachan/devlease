---
description: Read before you start using an Android emulator or iOS simulator. Explains how to lease a device with `devlease acquire`, pass it to your tests, and return it with `devlease release`.
---

# Leasing and returning devices

devlease shares Android emulators and iOS simulators among multiple sessions (such as Claude Code sessions) on the same Mac.
When you need a device, do not boot or stop one yourself. Always lease it from devlease.
This prevents you from stopping a device that another session is using, and prevents booting so many devices that the Mac runs out of memory.

Terms used below:

- lease: a record that one session has exclusive use of one device. Each lease has an `id` such as `l_36891a60`.
- owner: the process a lease belongs to. When the owner exits, the lease ends.
- reclaim: devlease ending a lease on its own, because the owner exited or the lease expired.
- booted by devlease: a device that devlease booted itself, as opposed to one started by hand. Only these are stopped automatically.

## Leasing a device

```sh
devlease acquire --platform android --api 36 --wait 10m
devlease acquire --platform ios --runtime 27.2 --wda --wait 10m
```

- `--api` and `--runtime` match a version and every version under it: `--api 36` matches 36 and 36.1, `--runtime 26` matches 26.0 and 26.2. `--api 36.1` matches only 36.1. For a preview system image, pass its codename (for example `--api CinnamonBun`); `devlease device candidates` shows what each AVD reports.
- Among the registered devices that match the filters, a running device that nobody has leased is leased to you.
- If there is none, a stopped device is booted and leased to you. devlease boots a device only while fewer devices than `max_running` in the config (2 per platform by default) are running. The count includes devices that are not registered or were booted by hand. At the limit, devlease stops a device that it booted and nobody holds to make room; if there is no such device, it waits.
- If no device can be leased within `--wait`, the command exits with an error. While waiting, the reason is printed on stderr (for example `waiting: the matching devices are all leased`).
- With `--wda`, devlease starts WebDriverAgent on the iOS simulator and returns its URL as `wda_url`. Run `devlease wda build` once beforehand.

On success, stdout contains the lease as JSON. Pass the device to your tests with these fields:

- Android: `serial`
- iOS: `udid`, and also `wda_url` with `--wda`

Which environment variables or options your tests read them from is up to your test tool. devlease does not decide their names.
Keep the `id`; you need it to renew and return the lease.

```json
{
  "id": "l_36891a60",
  "platform": "android",
  "device_id": "E2E_API36",
  "serial": "emulator-5554",
  "expires_at": "2026-12-12T04:31:19+09:00"
}
```

## Using a device outside tests

When you look at or operate the screen with tools such as mobile-mcp, lease the device from devlease first and use only the leased device.
Tools that list devices also show devices leased by other sessions, so do not pick a device from such a list.

## While you hold a lease

- The owner of the lease is the Claude Code process (`claude`) that called devlease. If there is no such process, the owner is the shell session of the terminal that called devlease.
- When the owner exits, the lease is reclaimed.
- The lease is also reclaimed when it expires (`lease_ttl`, 2 hours by default). To keep a device longer, run `devlease renew <id>`; it prints the lease with the new `expires_at`.

## Returning a device

```sh
devlease release <id>
```

Always return a device when you are done. If WDA was started with `--wda`, it is stopped on release. The command prints `{"released": "<id>"}`.
A device booted by devlease is stopped once nobody has leased it for `idle_timeout` (15 minutes by default) after it was returned. This is called the idle stop.
devlease never stops a device that was booted by hand.

## Checking the state

```sh
devlease status
```

Prints JSON with, for each registered device, its API level (`api`) or iOS runtime (`runtime`), whether it is running, which lease holds it (`lease_id`), and whether it was booted by devlease (`booted_by_devlease`). It also prints all leases.

## Registering devices

devlease leases only devices registered in the config file (`~/.config/devlease/config.yaml`). Physical devices are not supported.

```sh
devlease device candidates            # AVDs and simulators that are not registered yet, as JSON
devlease device add --avd E2E_API36
devlease device add --udid <UDID>
devlease device remove --avd E2E_API36
```

`device add` detects the API level or iOS runtime automatically. `device remove` refuses while the device is leased.
If your AVDs are not in `~/.android/avd`, set `android.avd_home` in the config.
