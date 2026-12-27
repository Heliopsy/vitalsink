---
name: change-schema
description: Change vitalsink PostgreSQL tables, partitions, roles or row-level security.
---

1. New forward-only migration. Never edit a released one.
2. Health table: `tenant_id`, RLS enabled and forced, policy, grants on the parent only.
3. Views: `security_invoker = true`.
4. Unique keys on partitioned tables include the partition column.
5. Service role owns nothing and has no `BYPASSRLS`.
6. Test: no tenant filter, no tenant set, direct partition read, dashboard login changing settings.
7. Large table: check the plan with synthetic data. Avoid long locks.
8. Update `docs/data-model.md`.
