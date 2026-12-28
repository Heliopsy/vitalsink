---
name: change-schema
description: Change vitalsink PostgreSQL tables, partitions, roles or row-level security.
---

1. New forward-only file in `internal/db/migrations/`. Never edit a merged one.
2. Health table: every key starts with `tenant_id`. Call `protect()`, it sets RLS and policies. Grant on the parent only.
3. Views: `security_invoker = true`.
4. Unique keys on partitioned tables include the partition column.
5. Service role owns nothing and has no `BYPASSRLS`. Work before the tenant is known: one narrow function, as in `00003`.
6. Test in `internal/db`: no tenant filter, no tenant set, direct partition read, dashboard login changing settings.
7. Shown on a dashboard: `GRANT SELECT` to `vitalsink_dashboard`, without secret columns, and add it to the list in `internal/db/dashboards_test.go`.
8. Large table: check the plan with synthetic data. Avoid long locks.
9. Update `docs/data-model.md`.
