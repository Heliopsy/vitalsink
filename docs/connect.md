# Connecting clients

The steps to connect something are in the [web app](web-app.md) itself, under **Devices**, **Connect something**. This page is for people who look after vitalsink: what was tried, where each statement comes from, and how to add a client.

For data from the past, see [Old data](backfill.md).

## What was tried

Checked on 2026-12-28. "Read only" means: checked against the official pages below and the source code of the app, never done on a real device.

| What you have | System | State |
|---|---|---|
| Own script | Linux | Tried against a running service: pairing, first value, and `run` from a systemd timer and in the bare environment of cron. With bash, dash, and awk from GNU, mawk and BusyBox. The two files for systemd were only checked with `systemd-analyze`, no cron job was added, and `loginctl enable-linger` was not run |
| Own script | macOS | The same script ran on Linux. The file for launchd was only read by a parser, `launchctl` never ran. Not tried on a Mac |
| Own script | Windows | The script ran in PowerShell 7.4 on Linux. The task was only checked for syntax. Not tried on Windows: Windows PowerShell 5.1, the encryption of the token and the Task Scheduler |
| Home Assistant | 2026.12 | Tried in containers with an invented walking pad and scale: pairing, workouts, values, history. The forms were looked at in a browser. One real KingSmith WalkingPad was connected, and its older walks arrived |
| iPhone, Apple Watch | iOS | Read only |
| Samsung phone, Galaxy Watch | Android | Works with one real Galaxy S22 Ultra: pairing and sending. With access to past data, it also sent more than a year of older values |
| Other Android phone | Android | One Pixel was paired. It had nothing in Health Connect, so nothing arrived |
| Garmin with a key | any | Works with a real account: pairing with the key, hourly sync and import. VO2 max of walking arrived too, cycling and rowing were tested with invented answers only |
| Garmin, Fitbit or Pixel Watch, Xiaomi, other watch or ring, scale | Android, iOS | Read only |

If you try one of these for real, please correct the steps and this table.

## Sources

All read on 2026-12-28. The menus of other apps change often, so read them again when somebody says that a step is wrong.

| Statement | Source |
|---|---|
| Android and iPhone app: names of buttons, permissions, messages, gaps | Source code of the reviewed versions, see [Android phone](android.md) and [iPhone](iphone.md) |
| Home Assistant: steps and messages | [The integration](https://github.com/Heliopsy/vitalsink-homeassistant), [Marketplace](https://www.home-assistant.io/integrations/marketplace/) |
| Where Health Connect is in the settings | [Google](https://support.google.com/android/answer/12201227) |
| Samsung Health: sharing, cloud sync, list of types | [Samsung for developers](https://developer.samsung.com/health/blog/en/accessing-samsung-health-data-through-health-connect), [questions and answers](https://developer.samsung.com/health/health-connect-faq.html) |
| Galaxy Watch: other phone, possible reset | [Samsung](https://www.samsung.com/uk/support/mobile-devices/how-to-reconnect-your-samsung-galaxy-watch-or-buds-series-to-a-new-phone/). That Samsung Health stays empty without Galaxy Wearable was seen by one person with a Galaxy Watch6 |
| Samsung: sleeping apps | [Samsung](https://www.samsung.com/us/support/answer/ANS00088422/) |
| Apple Health: who may read and write | [Apple](https://support.apple.com/en-us/108779) |
| iPhone: background refresh, app switcher | [Apple](https://support.apple.com/en-us/118408) |
| Garmin with Health Connect | [Garmin](https://support.garmin.com/en-US/?faq=JToBEy0jfe6pIygark2Ui5). The menu path is not given there, so the steps do not name one |
| Garmin with Apple Health | [Garmin](https://support.garmin.com/en-US/?faq=lK5FPB9iPF5PXFkIpFlFPA) |
| Fitbit and Pixel Watch: new name of the app, Health Connect, Apple Health | Google: [name](https://support.google.com/googlehealth/answer/17068213), [Health Connect](https://support.google.com/googlehealth/answer/14506680), [Apple Health](https://support.google.com/googlehealth/answer/17037331) |
| Xiaomi | [Cloud sync and Health Connect](https://www.mi.com/global/support/faq/details/KA-728033/), [other services](https://www.mi.com/global/support/faq/details/KA-230360/) |
| Withings | [Health Connect](https://support.withings.com/hc/en-us/articles/27322856325905-Partner-Apps-Sharing-data-with-Health-Connect), [Apple Health](https://support.withings.com/hc/en-us/articles/46746224229777-Partner-Apps-Apple-Health-Exporting-Withings-data-into-Apple-Health) |
| Oura | [Health Connect](https://support.ouraring.com/hc/en-us/articles/10786105824531), [Apple Health](https://support.ouraring.com/hc/en-us/articles/360025438734-Apple-Health-Integration) |
| WHOOP | [Health Connect](https://support.whoop.com/s/article/Google-Health-Integration-For-Android?language=en_US), [Apple Health](https://support.whoop.com/s/article/Apple-Health-Integration?language=en_US) |
| Polar | [Health Connect](https://support.polar.com/en/flow-app-health-connect), [Apple Health](https://support.polar.com/nz/support/connecting_polar_flow_with_apple_health) |
| Strava | [Health Connect](https://support.strava.com/en-us/articles/15401554-health-connect-and-strava), [Apple Health](https://support.strava.com/en-us/articles/15402024-apple-health-and-strava) |
| macOS: launchd, missed runs | [Apple, scheduled jobs](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/ScheduledJobs.html) |
| Windows: version of PowerShell, execution policy, encryption, task | Microsoft: [5.1](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_windows_powershell_5.1?view=powershell-5.1), [policies](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_execution_policies?view=powershell-5.1), [ConvertFrom-SecureString](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.security/convertfrom-securestring?view=powershell-5.1), [trigger](https://learn.microsoft.com/en-us/powershell/module/scheduledtasks/new-scheduledtasktrigger?view=windowsserver2025-ps), [settings](https://learn.microsoft.com/en-us/powershell/module/scheduledtasks/new-scheduledtasksettingsset?view=windowsserver2025-ps) |

The pages of Garmin and WHOOP could not be opened by a program. Their statements come from the text that a search showed of them, so check these first.

## The scripts

They are files in `internal/web/commands/`. The address `https://vitalsink.example` in them becomes the address of the page.

- The code is typed when the script asks. It is in no command, so not in the shell history either.
- Linux and macOS keep the token in `~/.config/vitalsink/header`, readable by the owner only. `curl` reads the file itself, so the token is not in the list of processes.
- Windows keeps it in `%LOCALAPPDATA%\vitalsink\token.txt`, encrypted for the signed-in user.

## Add a client

Everything the pages say is in `internal/web/clients.go`.

1. Add the client: its adapter, what it needs, how to install and pair it, what does not arrive, what to do if nothing arrives.
2. Add the way to each thing that uses it. A new kind of thing is one more entry in `things`.
3. Commands go into `internal/web/commands/`, one file for each block.
4. Add the sources and the state here. Leave out what is not confirmed.

The tests open every page and fail if a way names an adapter that does not exist, or if an adapter has no steps.
