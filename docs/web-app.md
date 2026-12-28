# Web app

Pages for people, on the same address as the uploads: look after devices, settings and people in the browser. Everything also works without JavaScript.

**State:** tested in a browser with invented data at 360, 768 and 1280 pixels width, in light and dark mode. The QR codes were read with a decoder, not with a phone. Garmin was tested with invented answers only.

## First sign-in

Each person needs a password, and somebody should be administrator:

```sh
just admin web password anna
just admin web admin anna on
```

The first command prints a password once. Open the address of vitalsink and sign in with the name `anna`. Then change the password under **Settings**.

Use the [private HTTPS address](network.md). On the server itself, `http://127.0.0.1:8080` works too, but without a link and QR code for phones.

## Devices

The first line says whether something needs attention. Below it is each phone, script and Garmin account, with the time of its last data.

- **Connect something:** choose what you have and on which system. The page then shows all steps for it: what you need, how to install the app, what to allow, how to pair, how to keep it running, what does not arrive and what to check. Each has its own address, for example `/devices/connect/garmin/key`. For a script there are commands to copy for Linux, macOS and Windows. What was tried on a real system is in [Connecting clients](connect.md).
- **The code:** shown once with a link and a QR code, and works once, for 20 minutes. Reloading does not show it again.
  - A new code replaces one that you have not used yet, also one made with `just admin pair`. So pair one device after the other.
- **Does it arrive?** The page with the code notices by itself when the device is paired and when its first data is here. `/devices/check` shows the same for the newest device, with what to check if nothing came.
- **Ways that are turned off** stay visible and say what to change, such as `VITALSINK_ADAPTERS` or a missing HTTPS address.
- **Needs a look:** a phone that sent nothing for 2 days, a device that sent nothing in the first day, a message that could not be read, or a problem with Garmin. A script can be silent as long as it wants.
- **Block:** the device can never send again. Its data stays. Pair it again to undo this.
- **Garmin:** enter, replace or forget a [Garmin key](garmin.md). It works only if `VITALSINK_GARMIN_SECRET` is set, which `just up` does. The page shows when data was last fetched, how far the history is and whether the key ends soon.

## Settings

- **Password:** at least 12 characters. All other sessions end.
- **Which source counts:** for values that more than one source measured. The first source in the list that has data for a day is shown. The others stay stored.
- **Insights:** turn each one on or off, set the sleep target and the maximum heart rate, see [Insights](insights.md).
- **Keep or delete data:** everything is kept forever unless you change this. The app first shows what would be deleted now and asks for confirmation. See [deleting old data](operating.md#deleting-old-data).
- **State of the server:** the last backup and background jobs that fail. It is the same for everybody.

## People

Only administrators see this page. They add people and make new passwords, each shown once. They do not see health data of others.

These need a command on the server:

```sh
just admin tenant delete ben
just admin web admin ben on
```

A new person also needs `just admin dashboards sync` for Grafana.

## Security

- The pages use the limited role of the service. Row-level security in the database keeps people apart, not the pages.
- Three things need a database function that checks the session itself: blocking a device, changing retention and everything under People. The service has no right to do them otherwise.
- Passwords are stored as PBKDF2 hashes, sessions as SHA-256 hashes. A session ends after 30 days.
- Wrong passwords are slowed down per name, up to 5 minutes, at the sign-in and when changing the password together.
- A new code or password travels to the next page in an encrypted cookie. It ends after a minute, or when it is shown. The database has only the hash.
- A Garmin key goes to Garmin for the check and is then stored encrypted. The service can read it, because it fetches with it, but no page shows it.
- Nothing is loaded from other hosts, and forms of other sites are refused.

## Limits

- An administrator can make a new password for somebody and sign in with it. That person notices, because the old password stops working.
- Whoever knows a name can slow down its sign-in with wrong passwords.
- Names of people cannot be changed.
- Which summaries are kept per metric can only be changed on the server, with `just admin summary set`.
