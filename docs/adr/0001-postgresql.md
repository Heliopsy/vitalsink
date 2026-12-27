# 1. PostgreSQL for everything

Accepted, 2026-12-27.

**Context.** Most rows are time series, but sleep, workouts, corrections, users and originals are not. One person makes about half a million heart rate rows a year.

**Decision.** Plain PostgreSQL with monthly partitions.

**Why not others.** InfluxDB would still need a second database. ClickHouse is made for far more data. TimescaleDB is an upgrade path from hundreds of millions of rows, once tested with row-level security.

**Cost.** Weaker compression than a time series database.
