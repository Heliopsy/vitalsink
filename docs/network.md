# Private network

vitalsink and Grafana answer on `127.0.0.1` only. Phones need HTTPS, so something on the same machine has to accept it and pass requests on. Two ways:

- **[Tailscale Serve](#tailscale-serve)**: the simplest. Works at home and away.
- **[Your own reverse proxy](#your-own-proxy)**: with WireGuard or at home only. More work, no other company involved.

**State:** the commands were compared with the documentation of Tailscale and Caddy on 2026-12-28. Neither route has been run with vitalsink yet, and no real phone has used one.

## Never public

Do not make vitalsink reachable from the internet:

- No port forwarding on the router, no public DNS record with a public address, no public tunnel.
- **Not `tailscale funnel`.** The command looks like `serve`, but publishes to the whole internet.
- Do not change `127.0.0.1` in `compose.yaml`.

Whoever has the address could otherwise try tokens and passwords, and every flaw in vitalsink or Grafana would be open to everyone.

## Tailscale Serve

1. Install Tailscale on this machine and on the phones, and sign in to the same network.
2. In the admin console, open **DNS**. Turn on **MagicDNS**, then **Enable HTTPS**.

   Certificates are listed in a public register, with the name of the machine and of your network. The data stays private, the names do not. Rename the machine first if its name says too much.
3. On this machine:
   ```sh
   tailscale serve --bg --https=443 http://127.0.0.1:8080
   tailscale serve --bg --https=8443 http://127.0.0.1:3001
   tailscale serve status
   ```
   If it reports missing rights, use `sudo`. Change the last numbers if you set other ports in `.env`.
4. The addresses are `https://<machine>.<network>.ts.net` for phones and the same with `:8443` for Grafana.

`--bg` keeps this running, also after a reboot. To stop one, repeat its command with `off` at the end. `tailscale serve reset` removes all.

Everyone in your Tailscale network can open both addresses, and so can people you shared the machine with. Uploads still need a token, Grafana a sign-in. To allow only some devices, use the access rules in the admin console.

Check that nothing is public. This must list nothing for this machine:

```sh
tailscale funnel status
```

## Your own proxy

For people who run WireGuard, or who need vitalsink at home only. Example with Caddy.

You need:

- A name in a domain you own, such as `health.example.org`, that points to the **private** address of this machine: the WireGuard one, for example `10.8.0.1`, or the one at home. Some routers block public names with private addresses. Then add the name in the router or in the DNS server of the VPN.
- A certificate that phones trust, see below.

```
{
	auto_https disable_redirects
}

health.example.org {
	bind 10.8.0.1
	tls /etc/caddy/health.pem /etc/caddy/health.key
	reverse_proxy 127.0.0.1:8080
}

health.example.org:8443 {
	bind 10.8.0.1
	tls /etc/caddy/health.pem /etc/caddy/health.key
	reverse_proxy 127.0.0.1:3001
}
```

`bind` matters: without it, Caddy listens on every address of the machine. The first block stops Caddy from opening port 80, which `bind` does not cover. Allow ports 443 and 8443 in the firewall for the VPN or the home network only.

### Certificate

| Kind | iPhone | Android |
|---|---|---|
| From a public authority such as Let's Encrypt | Works | Works |
| From your own authority, such as Caddy's `tls internal` | Only after you install its root certificate and turn it on under Settings, General, About, Certificate Trust Settings | **Not with [HealthLog Sync](android.md).** Android apps ignore certificates that you add yourself unless their developer allows it |

So use a public authority. With the DNS method it needs no open port: it only checks a record in your domain. Caddy can do this itself with a plugin for your DNS provider, which the standard download does not contain. Any other ACME client works too, with the two files as above. It must renew them and then run `caddy reload`.

The name of the certificate appears in the public register here too.

### Another proxy

It must

- pass on `/api/version`, `/api/health-connect/*`, `/health` and `/v1/*` without redirects,
- allow bodies of at least 5 MB, and requests that take a few minutes,
- pass answers on as they come and store none on its disk, because a download holds all data of a person,
- keep the `Host` header or set `X-Forwarded-Host`,
- not write request bodies or the `Authorization` header to its log.

Caddy keeps `Host`, and the example sets no limit on size or time. nginx allows only 1 MB unless you set `client_max_body_size`. vitalsink tells nginx not to store a download.

## Check

```sh
just check-ports
```

It lists each published port and fails if one listens on anything but localhost. It does not look at Tailscale, your proxy or other programs. From another device at home, `http://<address of this machine>:8080` must not answer.

On the phone, open `https://<name>/healthz` with the VPN on. It shows `ok`. With the VPN off, it must not load, unless you chose the way for home use only and are at home.

## Outbound traffic

```sh
just check-traffic 60
```

This records for 60 minutes and lists every host outside that the containers contacted, with name, address and port. Without a number it takes 10 minutes. Start a sync meanwhile. Expected are Garmin, what you configured, such as an identity provider, and the [message services of browsers](security.md#messages-to-browsers) if somebody turned messages on. It needs `tcpdump` but no root.

- Only the containers are watched. The backup copy, image downloads and Tailscale run on the host and do not appear.
- The name comes from the DNS answer seen during the recording. For an older connection it says `name not seen`.
- `just check-traffic --self-test` makes a deliberate connection from a throwaway container and checks that it is found.
