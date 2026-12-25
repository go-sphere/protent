# Changelog

## Unreleased

- `sphere.orm` proto options: `table`, `column` and `enum_string`.
- `protoc-gen-sphere-orm`: generates the client, the predicates and the schema
  of all table messages.
- Runtime for tables defined by proto3 messages: queries, aggregates, creates,
  bulk creates, updates, deletes, upserts, relation predicates, transactions,
  migration, and `RedactDeep` for sensitive fields.
