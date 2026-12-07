# The schema migration lock is scoped to the connected database

- Status: accepted
- Date: 2026-12-07

`store.Migrate` serialises migrators so that one schema version is applied once. It reads the ledger, plans the pending versions and applies them while holding a lock. On PostgreSQL that lock is `pg_advisory_lock`, and the server scopes advisory locks to the database that took them. On MySQL the lock was `GET_LOCK('odh_schema_migration')`, and MySQL user-level lock names are unique across the whole server: two databases on one instance share the name, and therefore take turns for no reason. The invariant both engines need is one migrator per database, because the ledger the lock protects lives inside that database.

The shared name was visible as contention in the test contract, which creates one fresh database per engine-backed case — about 450 databases per suite, each created, migrated with all 16 versions and dropped. Eight concurrent fresh MySQL databases took 6.2s behind the shared name and 2.2s with the name scoped; the same eight-way parallelism was already available to PostgreSQL (2.34s → 0.68s). With the name scoped the full suite with both DSNs went from 6m07s to 4m20s, 1647 cases green, and the hazard that the (since removed) `docs/agents/test-environment.md` recorded — one database-backed run at a time — disappears.

The MySQL lock name is now derived from the connected schema: the constant prefix `odh_schema_migration:` and a 32-character SHA-256 of `DATABASE()`, which keeps the name inside MySQL's 64-character limit for any schema name. A session that has no schema selected takes no lock and the migration is refused with `ErrSchemaLock` rather than running unserialised. PostgreSQL is unchanged: the advisory lock the server already scopes to the database is the shape the MySQL lock now copies.

Decided on [Cut CI and suite wall time: cached verbose re-run, MySQL migration lock scoped to one database](https://github.com/jayyu-asl/OpenDataHub/issues/130).

## Considered options

1. **Derive the MySQL lock name from the connected schema.** Chosen: the invariant is per database, the ledger is per database, and the scoping costs one expression in the lock and release statements.
2. **Keep the server-wide name and give concurrent database-backed runs their own MySQL instance.** Rejected: it moves the contention into runner cost and leaves the production shape wrong for an operator who runs more than one database on one server.
3. **Use the bare schema name as the lock name.** Rejected: user-level lock names are a flat namespace on the instance, so a bare schema name is indistinguishable from a lock another application takes under the same name, and the guard stops being recognisable in the server's own reporting.
4. **Take the lock as a row in a per-schema lock table.** Rejected: it adds state to the migration path, and a migrator that crashes leaves a row that has to be expired; a session-level lock is released when the session ends.
5. **Drop the MySQL lock.** Rejected: two migrators would read the same empty ledger and both apply the first version.

## Consequences

- **Independent databases migrate concurrently.** Packages of the test contract stop queueing behind each other, and an operator may migrate two databases on one MySQL server at the same time. The gain is largest where cores are idle: 16 cores give 6m07s → 4m20s, while the 4-vCPU CI runner is bound by its own CPU and showed no measurable change.
- **The same database still admits one migrator.** The wait, the refusal and `ErrSchemaLock` are unchanged for that case, and a test pins that a held lock on one database does not block another.
- **The lock name no longer reads as one fixed string.** It carries the prefix and a hash of the schema name, so the guard is found by the prefix and this record rather than by its exact name.
- **A fresh MySQL database still costs about 0.9s of migration.** The lock was the serialisation, not the work: sharing a migrated template across cases remains a separate change, and a PostgreSQL template database is the cheaper of the two.
