# 3. River by default, Temporal optional

Accepted, 2026-12-27.

**Context.** Jobs are short and safe to repeat. Some installs may already run Temporal or grow large.

**Decision.** River inside PostgreSQL is the default. Temporal can be selected. A small interface covers starting, scheduling and status.

**Rules.** Pending work lives in our tables, not in the engine. One engine is active at a time. Only features both have are used.

**Cost.** Two engines to test. Temporal does not raise the limit of PostgreSQL.
