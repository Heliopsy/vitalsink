No task starts before the plan is approved. Sections 5 and 6 depend on the phone; build the one that is needed first.

## 1. Decide and verify

- [ ] 1.1 Answer the open questions in design.md
- [x] 1.2 Review what the chosen phone app sends, and where, at a fixed commit
- [ ] 1.3 Check each planned Garmin path with a real key, entered locally, and record which data exists

## 2. Foundation

- [x] 2.1 Add the Go module, and lint, vet, race-enabled tests and a vulnerability check to `just check` and CI
- [x] 2.2 Write the Podman compose file: localhost ports, pinned images, health checks
- [x] 2.3 Create the schema, monthly partitions, roles and row-level security
- [x] 2.4 Test isolation: missing filter, missing tenant, direct partition access, views, changed session settings
- [x] 2.5 Add commands for tenants, pairing codes, devices and status

## 3. Core data

- [x] 3.1 Store originals first, with status and replay
- [x] 3.2 Add the metric catalogue and unit conversion
- [x] 3.3 Store readings and sessions with corrections, split records and deletions
- [x] 3.4 Add the job interface with River as default, and test that two service copies do not repeat work
- [x] 3.5 Build hourly and daily summaries, including late data and clock changes
- [x] 3.6 Add source priority and the combined views
- [x] 3.7 Add opt-in retention with preview and frozen summaries

## 4. Garmin

- [x] 4.1 Add key entry, encryption, token exchange and expiry warning
- [x] 4.2 Add hourly sync and the paced, resumable history import, keeping the MIT notice for anything ported from the fork
- [x] 4.3 Choose a maintained Go library for FIT files and import activity files
- [ ] 4.4 Compare one week with Garmin Connect
- [x] 4.5 Fetch the VO2 max per sport, also for accounts whose import is over
- [x] 4.6 Fetch and keep everything else that a personal key can read
- [x] 4.7 Read scores, goals and ranges from the daily answers, also from stored originals after an update
- [x] 4.8 Show them on the pages for the day, heart, sleep, activity and body

## 5. Android

- [x] 5.1 Implement version, pairing, state and batch endpoints
- [x] 5.2 Test with recorded synthetic messages: retries, split records, deletions, limits
- [ ] 5.3 Build the reviewed commit and sign it with the user's key
- [ ] 5.4 Compare one week with Samsung Health, including which types are missing

## 6. iPhone

- [x] 6.1 Implement health, capabilities, pairing and batch endpoints
- [x] 6.2 Test against the published schema and its sample files
- [ ] 6.3 Pair a real iPhone and compare one week with Apple Health

## 7. Generic format

After the first phone works.

- [x] 7.1 Publish the versioned JSON format with examples
- [x] 7.2 Add its adapter, off by default, and test valid, invalid and repeated messages

## 8. Charts and operations

- [x] 8.1 Create the Grafana organizations, database logins and dashboards per tenant
- [x] 8.2 Add optional single sign-on and test it with Kanidm and Authentik, including unmapped users and a provider that is down
- [x] 8.3 Add nightly encrypted backups and a copy on another device
- [x] 8.4 Test a full restore. Connect real phones only after this passes
- [ ] 8.5 Set up private HTTPS and check that nothing else is reachable
- [ ] 8.6 Record outbound traffic during a sync and confirm that only Garmin and the configured identity provider and backup target are contacted
- [x] 8.7 Measure RAM, CPU and disk use with one year of synthetic data for five tenants
- [x] 8.8 Add sign-in, sessions and the page frame of the web app
- [x] 8.9 Add the today page and the heart, sleep, activity and body pages
- [x] 8.10 Add devices, Garmin, settings and people
- [x] 8.11 Add optional single sign-on to the web app
- [x] 8.12 Test the web app in a browser on a small and a large screen, with two people
- [x] 8.13 Give the web app a look of its own, and quieter pages with one clear message each
- [x] 8.14 Add any day, the week at a glance and links between values
- [x] 8.15 Let phones add the app to the home screen
- [x] 8.16 Add steps to connect every supported client on each system
- [x] 8.17 Let each person choose their time zone, dates, clock, week start and units
- [x] 8.18 Let each person download all their data as an archive
- [x] 8.19 Show each person what arrived and what failed, and let them try again
- [x] 8.20 Publish a public image for amd64 and arm64 with each version
- [x] 8.21 Show what several devices measured side by side
- [x] 8.22 Let people choose between the official Android app and their own build
- [x] 8.23 Show how much space each connection takes up
- [x] 8.24 Let people choose any dates for the charts
- [x] 8.26 Ask both phone apps for every type they can send, and keep those without a metric
- [x] 8.27 Prove that the download holds all originals of every adapter and kind
- [x] 8.28 Let people choose a nickname, and share cards as pictures
- [x] 8.29 Give Home Assistant its own steps under Connect something
- [x] 8.30 Let people list the workouts of one sport
- [x] 8.31 Show the route of a workout, a map of all routes with a timeline, and all-time figures
- [x] 8.32 Show a summary of the last full week beside the usual one, with a link from Today
- [x] 8.33 Let people write notes on days, and mark them in the charts and dashboards
- [x] 8.34 Use the names of the web app in the dashboards
- [x] 8.35 Tell people about silent sources, Garmin keys and the new week with Web Push, and offer to install the app
- [x] 8.36 Show streets under the routes from a map file on the own server
- [x] 8.37 Add a page about vitalsink with its version and links

## 9. Insights

Needs several weeks of real data. Imported Garmin history counts.

- [x] 9.1 Document each formula, its minimum amount of data and its limits
- [x] 9.2 Add normal ranges, trends and unusual days
- [x] 9.3 Add workout and sleep insights
- [x] 9.4 Add links between metrics with sample sizes
- [x] 9.5 Add an insights dashboard and test with known synthetic data

## 10. Temporal option

After sections 1 to 9 work on River.

- [x] 10.1 Add Temporal behind the same job interface, selected by configuration
- [x] 10.2 Run the same job tests on both engines, using a throwaway Temporal server in Podman
- [x] 10.3 Test changing engines with unfinished work, and an unreachable Temporal server

## 11. Finish

- [x] 11.1 Write setup, restore, key renewal and app update guides
- [ ] 11.2 Remove test containers, volumes and images
- [ ] 11.3 Archive this change
