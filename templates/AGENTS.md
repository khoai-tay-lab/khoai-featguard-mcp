# Feature Guard workflow

Follow this loop for every coding request:

1. Call `inspect_context` **before editing any file**. Read the feature owners, dependencies, strict invariants, `.featguard/01-use-case.puml`, `.featguard/03-class.puml`, and the returned Activity diagrams. Read the full activity slug list. If more than five activities exist and none match the work, call `inspect_context` again with relevant `keywords` before editing.
2. Edit code while preserving invariants. Call `upsert_feature` for **every changed feature**. Declare only existing repository files, remove deleted or renamed paths, and keep dependencies current. **Always write feature names, descriptions, invariants, and PlantUML content in English**, regardless of the user's language.
3. **Always call `upsert_uml` after the last `upsert_feature` in every coding session.** Update the system-wide Use Case or Class diagram when capabilities or interfaces change. Create or update one `.featguard/activities/<use-case-slug>.puml` per affected workflow; use `delete_activities` for obsolete use cases. Replace starter placeholders during bootstrap. Supply a reviewed, current diagram even when a code edit leaves the diagram's meaning unchanged. Each PlantUML document must start with `@startuml` and end with `@enduml`.
4. Call `finalize_check` after graph and UML synchronization. If it reports graph drift or missing UML synchronization, fix it with `upsert_feature` or `upsert_uml` and retry. Complete the task only after it passes.
