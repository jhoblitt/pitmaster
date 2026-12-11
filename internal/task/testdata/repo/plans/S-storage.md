# Phase 2 unit S: storage

A level-one heading is not a definition. Three words of label stand before
the colon, which is what keeps `S` from reading as a task id.

## Scope

A heading with no colon is prose.

### Round 8: the plan after the cuts

A heading whose last word before the colon is not an id is prose too.

### Task S0: the base

- **Layer:** storage. **Cluster:** no.
- **Depends on:** nothing. **PR:** one.

### Task S1: one prerequisite

- **Depends on:** S0.

### Task S2: two prerequisites, and the only task with criteria

- **Depends on:** S0, S1. **PR:** one.

### Task S3: a merged release

- **Depends on:** S0 merged. **PR:** one.

### Task S4: `and` as the separator

- **Depends on:** S0 and S1.

### Task S5: both separators, one release each

- **Depends on:** S0, S1 merged and S3. **PR:** one.

### Task S6: every task

- **Depends on:** *. **PR:** one.

### Task S7: the field is not the first on its list item

- **Consumes:** S0's output. **Depends on:** S1. **PR:** one.

### Task S10: a sample in a fenced block

A fenced block is skipped, so neither the comment below nor the declaration
inside it is read as Markdown.

```yaml
# Task S99: not a definition
plans:
  - "*.md"
```

- **Depends on:** S0, S1. **PR:** one.
