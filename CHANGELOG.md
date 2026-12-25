# Changelog

## Unreleased

- `sphere.orm` proto options: `table`, `column` and `enum_string`.
- `protoc-gen-sphere-orm`: generates the client, the predicates and the schema
  of all table messages.
- Runtime for tables defined by proto3 messages: queries, aggregates, creates,
  bulk creates, updates, deletes, upserts, relation predicates, transactions,
  migration, and `RedactDeep` for sensitive fields.
- `ent/`: a copy of the `dialect` packages of ent v0.14.6, so that projects do
  not depend on ent. Import them from `github.com/go-sphere/orm/ent`.
- `Migrate` takes over a database that ent created, including columns with NULL
  that no longer accept it.
