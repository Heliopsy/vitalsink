# Troubleshooting

Start with these two:

```sh
just admin status      # devices, messages, jobs, last backup
podman compose logs    # what the containers say
```

In the web app, **Devices**, **Sync history** says what arrived from each source and why something failed. Never post logs or pictures with your values. If nothing here helps, use the [bug form](https://github.com/Heliopsy/vitalsink/issues/new?template=bug.yml).

## Start and address

| What you see | What to do |
|---|---|
| `just up` stops because the backup failed | Repair the [backup](backup.md) first. Nothing was changed. You can [go on without one](backup.md#before-updates) at your own risk |
| The port is in use | Choose others in `.env`, see [Install](install.md#start) |
| It runs here, but the phone does not reach it | That is intended: it answers on this machine only. Set up [private HTTPS](network.md) |
| The address opens at home but not away, or the other way round | The name must lead to the private address, also inside a VPN. Some VPNs answer names themselves, and some routers block public names with private addresses |
| `Forbidden` from your own proxy | The proxy sees an address that is not on its list. Look in its log which one it is. A name that leads to the public address is a common reason |
| It is gone after a reboot | See [Start after a reboot](install.md#start-after-a-reboot) |

## Pairing

| What you see | What to do |
|---|---|
| The code is not accepted | It works once, for 20 minutes, and locks after five wrong tries. Create a new one |
| The Android app refuses the address | It needs HTTPS with a certificate that the phone trusts. `https://<address>/api/version` must open in the browser of the phone |

## Data is missing

| What you see | What to do |
|---|---|
| Nothing from Samsung Health | Samsung Health must write to Health Connect, and the app must read from there. See [Android](android.md) |
| An iPhone sends late | iOS decides when, and never while the phone is locked. Open the app and tap **Sync Now**. See [iPhone](iphone.md) |
| A kind of data is missing on the iPhone | iOS does not tell the app what you refused. Look at the permissions in Apple Health |
| Garmin shows `key_expired` or `key_rejected` | Enter a new key under **Devices** |
| Garmin shows `key_unreadable` | The file `secrets/garmin_secret` changed. Enter the key again |
| Garmin shows `rate_limited` | Wait. It continues by itself. See [all messages](garmin.md) |
| **Kept, not shown** | No error. vitalsink has no place for this kind yet, and keeps the original |
| **Waiting** | Stored but not read yet. A job does it within about 15 minutes |
| **Failed** | Update, then **Read again** |
| An uploaded file is refused | Files with a password are not read. Unpack it with the password, then pack it again without. See [Old data](backfill.md) |

## Numbers look wrong

| What you see | What to do |
|---|---|
| Fewer steps than both watches together | Right: two watches on one day are not added up. **Compare** shows each one |
| Another watch than you expect is shown | Under **Settings**, **Which device to show** |
| A strange record under **All time** | The link leads to the day, where you see the source |
| Days are shifted | Set your time zone in **Settings**. Past days are calculated again in the background |

## Grafana

| What you see | What to do |
|---|---|
| Charts say `password authentication failed` | `just admin dashboards sync` |
| Wrong days after a change of the time zone | `just admin dashboards sync` |
| You cannot sign in after restoring a backup | Grafana's own data is not in it. Set new passwords with `just admin dashboards password <name>` |
