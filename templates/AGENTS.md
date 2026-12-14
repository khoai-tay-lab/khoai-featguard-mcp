# Feature Guard workflow

Follow this loop for every coding request:

1. Call `inspect_context` **before editing any file**. Read the direct feature owners, one or two hops of dependencies and dependents, every strict invariant, and the full Use Case, Activity, and Class diagrams returned from `.featguard/`. If the graph is empty or a diagram is a starter placeholder, scan the repository and populate it.
2. Edit code while preserving invariants. Call `upsert_feature` for **every changed feature**. Declare only existing repository files, remove deleted or renamed paths, and keep dependencies current. **Always write feature names, descriptions, invariants, and all PlantUML content in English**, regardless of the user's language.
3. Call `upsert_uml` whenever features or interactions, workflows, or class/struct architecture change. Replace the affected `.featguard/01-use-case.puml`, `02-activity.puml`, or `03-class.puml` with complete, valid `@startuml` ... `@enduml` content. Replace starter placeholders during bootstrap.
4. Call `finalize_check` after all edits and upserts. If it reports drift, fix the listed graph entries or files with `upsert_feature`, then call `finalize_check` again. Complete the task only after it passes.
