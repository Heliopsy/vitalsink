# 4. Existing phone apps, separate adapters

Accepted, 2026-12-27.

**Context.** Reading Samsung and Apple data needs an app on the phone. Two Apache-licensed apps already send to any server.

**Decision.** Act as the server for HealthLog Sync and Health Bridge. Each source is a separate adapter that is off by default.

**Why.** No phone app to maintain, and an app can be replaced without losing data.

**Cost.** We depend on formats we do not control. The raw archive makes repairs possible.
