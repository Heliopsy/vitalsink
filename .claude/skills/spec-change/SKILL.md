---
name: spec-change
description: Plan or change vitalsink behaviour with OpenSpec. Use before writing any feature code.
---

1. `openspec list`. Extend an open change if it fits.
2. Else `openspec new change <kebab-name>`.
3. Write `proposal.md`, then `specs/<capability>/spec.md`. Add `design.md` and `tasks.md` before building.
4. Requirement: SHALL, one behaviour, at least one WHEN/THEN scenario.
5. `just specs`.
6. Stop. Get approval. Then build in task order and tick tasks. Tests name their requirement, `just coverage` checks it.
7. All tasks done: `openspec archive <name>`. Never edit `openspec/specs/` by hand.
