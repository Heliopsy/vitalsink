# vitalsink

Your health data from every device, on your own server.

> **Status: early.** The foundation runs: database, tenants and device pairing. It cannot collect or show health data yet.

vitalsink will collect data from Garmin, Samsung Health, Apple Health and other sources, keep every original, and turn it into one clean set of readings, sleep and workouts.

- **Automatic.** No manual exports. Garmin through your own API key, phones through existing open-source apps.
- **Nothing lost.** Originals are kept. Deleting old data is opt-in.
- **Overlaps handled.** Every device is stored, one is shown.
- **Several people.** Kept apart inside the database.
- **Private.** No telemetry, no cloud of ours.
- **Small.** One Go service, PostgreSQL and Grafana.

## Read more

- [Install](docs/install.md)
- [Documentation](docs/README.md)
- [The plan](openspec/changes/build-vitalsink/proposal.md) and [its tasks](openspec/changes/build-vitalsink/tasks.md)
- Later: [second phase](openspec/changes/add-second-phase/proposal.md), [Oura, WHOOP, Polar, Withings, Strava](openspec/changes/add-cloud-providers/proposal.md), [health records](openspec/changes/add-health-records/proposal.md)
- [Contributing](CONTRIBUTING.md) and [security](SECURITY.md)

vitalsink is not a medical device and gives no medical advice. It is not affiliated with any company named here.

## License

[MIT](LICENSE)
