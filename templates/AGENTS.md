# Feature Guard workflow

Follow this loop for every coding request:

1. Call `inspect_context` **before editing any file**. Read the direct feature owners, one or two hops of dependencies and dependents, and every returned strict invariant. If the graph is empty, scan the repository and identify its initial features.
2. Edit code while preserving those invariants. Call `upsert_feature` for **every changed feature**. Declare only existing repository files, remove deleted or renamed paths, and keep dependencies current. **Always write feature names, descriptions, and invariants in English**, regardless of the user's language.
3. Call `finalize_check` after all edits and upserts. If it reports drift, fix the listed graph entries or files with `upsert_feature`, then call `finalize_check` again. Complete the task only after it passes.
