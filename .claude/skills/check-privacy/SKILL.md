---
name: check-privacy
description: Check vitalsink for leaked secrets, health data or new outbound traffic. Use before a commit, release or new dependency.
---

1. `just secrets`.
2. Read the staged diff. Look for real names, emails, addresses, hosts, locations, device ids, exports.
3. Fixtures: synthetic only.
4. Logs and errors: ids and counts only. Podman copies container output to the system log.
5. New dependency: license, maintenance, network calls. Closed source: no.
6. New outbound host: needs a spec and a line in `docs/security.md`.
7. Found a leak: stop, do not push, rotate the secret.
