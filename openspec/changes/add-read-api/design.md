## Context

Another program reads one person's data over HTTP. It needs the same combined view the web app shows, and it needs to stay in sync without pulling everything again. The service role works under row-level security and has to resolve a token before it knows the tenant.

## Decisions

### A table of its own for app tokens

`app_token` holds the hash, name, scope, end, last use and revocation of each token. Device tokens stay in `credential`. So the upload addresses, which look only in `credential`, never accept an app token, and the read addresses, which look only in `app_token`, never accept a device token. Nothing has to check an adapter name.

As with devices, the service may insert a token for the signed-in person (the policy keeps the tenant), but cannot change one. `authenticate_app` finds the token before the tenant is known, and `web_revoke_app` needs the person's session, so no other part of the service can bring a revoked token back. Both belong to `vitalsink_identity`. The last use is written at most once a minute, so a long pull does not write on every page.

Tokens are `vsr_` and 26 random base32 characters (130 bits). The prefix helps secret scanners find them. At most 20 active tokens per person.

Rejected: a row in `credential` with a special adapter. Every page that lists devices, sizes or history would have to leave it out, and a forgotten filter would show an app as a phone.

### The combined view

Daily figures come from `combined_day`. Readings are those of the source that `combined_day` shows for their metric and local day, so a reading is in the API exactly when its day shows its source. A metric whose daily figures are turned off has no combined view and no readings in the API.

Sleep and workouts of all sources are returned. Those that the web app would leave out, because a preferred session of another source covers more than half of the shorter one, have `"shown": false`.

### Change tracking

`reading` has no time of arrival or change, and the combined view also changes without any reading changing: when another source is ranked first, or a new source starts to count on a day. What is reliable is the moment the summaries of a day are rebuilt, because every change of data marks its day for that.

So `summary.Rebuild` writes `(metric, day)` into `changed_day` with the id of its transaction (`xid8`), and so does a new order of sources for every day of that metric. A change cursor holds `pg_current_snapshot()` of the pull that issued it: which transactions it saw. The next pull returns the days whose `changed_xid` that snapshot did not see (`pg_visible_in_snapshot`). Every transaction that committed before the pull was seen, every later or still running one was not, so no change is missed, and a day comes again only when it changed again.

Rejected: only the lowest running id (`pg_snapshot_xmin`). It is shorter, but ids are counted for the whole cluster, so one long transaction anywhere, even in another database, would make every pull repeat all days changed since.

For a changed day the API returns all readings now shown and the ids of every other reading of that metric and day, of all sources, deleted ones included. The client replaces what it has. It needs no idea of sources or priorities.

Changes appear after the next summary run, within about 5 minutes of the data.

The cursor also holds the system identifier of the database. After a restore into a new install the transaction ids start again, so a cursor from before would skip changes. A different identifier, or a snapshot from beyond the current one, answers 410, and the client pulls everything again. Retention deleting old readings is not a change: the figures stay, and so may the client's copy.

Rejected: a time column on `reading` and `session`. A transaction that started before a pull but committed after it would carry an older time and be missed. It also would not cover a new order of sources.

### Pages

Readings are ordered by start, metric, source and record. The cursor is that key, base64 encoded, together with a hash of the query and the change cursor of the first page, so every page of one pull ends with the same change cursor. A changed pull returns whole days, at least one per page.

### Rate limit

A token bucket per hash of the presented token, in memory: 60 requests at once, then one per second. With several copies of the service each counts on its own. Unknown tokens are limited the same way. Guessing 130 bits is no risk, so there is no limit for the whole server that an attacker could use to lock out others.

### Answers

JSON only. Times in UTC, RFC 3339, with `offset_minutes` where the source gave a local time, and local days as `YYYY-MM-DD` in the person's time zone. Errors are `{"error": code, "message": text}`. Ids are strings: a reading's id is a hash of source, metric, start and record, so it stays when a value is corrected in place.

Logs carry ids and counts only, never values, tokens or query strings.

## Risks

- A token reads everything of the person. A leaked token is as bad as a leaked download, until it is revoked.
- Pulls of years of readings are large. Pages keep each request small, but the total stays.
- The deleted ids of a changed day include readings of other sources, which can be many.
