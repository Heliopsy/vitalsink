---
name: add-adapter
description: Add a data source to vitalsink, such as a phone app, cloud provider or file import.
---

1. Check provider terms and personal access first. Not allowed: stop.
2. Spec it with `spec-change`. Off by default. Phone app: add its name to `identity.Adapters`.
3. Adapter does three things: check credential, store original, map to common readings and sessions. Nothing else. Register its parser in `internal/adapters`.
4. Map units and names through the metric catalogue. Ask the source for everything it has. Count types without a metric as unknown, never fail on them.
5. Test with synthetic messages: repeat, correction, deletion, split record, invalid, oversized, late.
6. Tell apart: dead login, missing permission, plan limit, temporary fault.
7. Rotating refresh token: save the new pair before using it. One refresh at a time.
8. Add the steps for people to `internal/web/clients.go`, see `docs/connect.md`.
9. Explain its originals in `internal/adapters/about.go`, for the README of a download.
10. Update `docs/sources.md`: data, gaps, limits, date checked.
