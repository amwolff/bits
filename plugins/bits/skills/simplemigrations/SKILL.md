---
name: simplemigrations
description: Use when working with database migrations in Go using simplemigrations, creating migration adapters, integrating migrations with dbx-generated code, or setting up schema versioning. Covers MigrateToLatest, MigrateToLatestWithSchema, and the adapter pattern for dbx integration.
---

# simplemigrations - Database Migration Library

`simplemigrations` helps you run ordered database migrations in Go while staying agnostic to the underlying transport. You provide transactional primitives and the package coordinates schema upgrades.

## Installation

```bash
go get github.com/amwolff/simplemigrations
```

## Core Concepts

### Interfaces

```go
// MinimalTx executes migration queries and manages schema versions.
// This is the minimum interface needed for MigrateToLatest.
type MinimalTx interface {
    ExecContext(ctx context.Context, query string, args ...any) error
    LatestSchemaVersion(ctx context.Context) (int, error)
    CreateSchema(ctx context.Context, version int, comment string) error
}

// Tx wraps MinimalTx with commit and rollback semantics.
type Tx interface {
    MinimalTx
    Commit() error
    Rollback() error
}

// DB opens transactional connections and reports the active dialect.
// Required for MigrateToLatestWithSchema.
type DB interface {
    Dialect() Dialect
    Open(ctx context.Context) (Tx, error)
    ExecContext(ctx context.Context, query string, args ...any) error
}

// Logger records diagnostic messages about migration progress.
type Logger interface {
    Debug(ctx context.Context, msg string, args ...any)
    Info(ctx context.Context, msg string, args ...any)
    Warn(ctx context.Context, msg string, args ...any)
}
```

### Migration Structure

```go
type Migration struct {
    Queries        []string  // SQL statements to execute
    Version        int       // Unique version number (must be ordered)
    VersionComment string    // Description of the migration
}
```

The migrations slice must not be empty.

## Primary Functions

### MigrateToLatest

General entry point for running migrations within a provided transaction:

```go
func MigrateToLatest(
    ctx context.Context,
    log Logger,
    tx MinimalTx,
    migrations []Migration,
    freshDB bool,  // Skip version check if true (new database)
) error
```

The caller owns the transaction and must commit it.

### MigrateToLatestWithSchema

PostgreSQL-specific function that opens and commits its own transaction and can create isolated schemas:

```go
func MigrateToLatestWithSchema(
    ctx context.Context,
    log Logger,
    db DB,
    schema string,      // Schema name (empty = default schema)
    temporary bool,     // If true, cleanup will drop the schema (requires a schema name)
    migrations []Migration,
    shouldRetry func(err error) bool,  // Fresh database predicate; must not be nil
) (cleanup func() error, err error)
```

`cleanup` is non-nil whenever `err` is nil. It reuses `ctx`, so `ctx` must still be valid when `cleanup` runs.

### The shouldRetry Predicate

On a fresh database, reading the latest version fails because the schema_versions table doesn't exist yet. Returning true from `shouldRetry` starts over **with the version check skipped**, which runs every migration from the beginning. The predicate must therefore:

- **Return true for the missing table.** A predicate that always returns false can never migrate a fresh database.
- **Return false for everything else.** Don't use it for transient errors such as serialization failures: on an existing database, the retry would run already applied migrations again.
- **Return true only once.** The library doesn't limit retries. A migration that refers to a table that doesn't exist fails with the same error code and would otherwise loop forever.

```go
import (
    "errors"

    "github.com/jackc/pgx/v5/pgconn"
)

// retryOnFreshDatabase allows a single retry after a missing table error.
// Create a new predicate for every MigrateToLatestWithSchema call.
func retryOnFreshDatabase() func(error) bool {
    var retried bool
    return func(err error) bool {
        var pgErr *pgconn.PgError
        if retried || !errors.As(err, &pgErr) || pgErr.Code != "42P01" { // undefined_table
            return false
        }
        retried = true
        return true
    }
}
```

### Helper Functions

```go
// RollbackUnlessCommitted safely rolls back if not already committed
func RollbackUnlessCommitted(ctx context.Context, log Logger, tx Tx) error

// SetSearchPathTo changes PostgreSQL search_path within a transaction
func SetSearchPathTo(ctx context.Context, tx MinimalTx, schema string) error

// NopLogger discards all log messages
var _ Logger = NopLogger{}
```

## Integration with DBX

The recommended pattern for combining simplemigrations with dbx-generated code.

### Step 1: Define schema_version Model in DBX

Add this to your `.dbx` file:

```dbx
model schema_version (
    key number

    field number  int
    field comment text
)

create schema_version ( )

read first (
    select schema_version.number
    orderby desc schema_version.number
)
```

This generates:
- `Create_SchemaVersion(ctx, number, comment) (*SchemaVersion, error)`
- `First_SchemaVersion_Number_OrderBy_Desc_Number(ctx) (*Number_Row, error)`, which returns a nil row when the table is empty

### Step 2: Generate DBX Code

```bash
dbx golang -p yourpkg -d pgx schema.dbx .
dbx schema -d pgx schema.dbx .
```

Or use go:generate:

```go
//go:generate dbx golang -p yourpkg -d pgx schema.dbx .
//go:generate dbx schema -d pgx schema.dbx .
```

### Step 3: Create Adapter Types

```go
package yourpkg

import (
    "context"

    "github.com/amwolff/simplemigrations"
)

// Ensure interface compliance
var (
    _ simplemigrations.DB = (*DBAdapter)(nil)
    _ simplemigrations.Tx = (*TxAdapter)(nil)
)

// DBAdapter wraps dbx-generated DB to implement simplemigrations.DB
type DBAdapter struct {
    db *DB  // dbx-generated type
}

func NewDBAdapter(db *DB) *DBAdapter {
    return &DBAdapter{db: db}
}

func (a *DBAdapter) Dialect() simplemigrations.Dialect {
    return simplemigrations.DialectPostgres
}

func (a *DBAdapter) Open(ctx context.Context) (simplemigrations.Tx, error) {
    tx, err := a.db.Open(ctx)
    if err != nil {
        return nil, err
    }
    return &TxAdapter{tx: tx}, nil
}

func (a *DBAdapter) ExecContext(ctx context.Context, query string, args ...any) error {
    _, err := a.db.ExecContext(ctx, query, args...)
    return err
}

// TxAdapter wraps dbx-generated Tx to implement simplemigrations.Tx
type TxAdapter struct {
    tx *Tx  // dbx-generated type
}

func (a *TxAdapter) ExecContext(ctx context.Context, query string, args ...any) error {
    _, err := a.tx.ExecContext(ctx, query, args...)
    return err
}

func (a *TxAdapter) LatestSchemaVersion(ctx context.Context) (int, error) {
    row, err := a.tx.First_SchemaVersion_Number_OrderBy_Desc_Number(ctx)
    if err != nil {
        return 0, err
    }
    if row == nil {
        return 0, nil  // No versions yet
    }
    return row.Number, nil
}

func (a *TxAdapter) CreateSchema(ctx context.Context, version int, comment string) error {
    _, err := a.tx.Create_SchemaVersion(ctx,
        SchemaVersion_Number(version),
        SchemaVersion_Comment(comment),
    )
    return err
}

func (a *TxAdapter) Commit() error {
    return a.tx.Commit()
}

func (a *TxAdapter) Rollback() error {
    return a.tx.Rollback()
}
```

### Step 4: Define Migrations

```go
var Migrations = []simplemigrations.Migration{
    {
        // Version 1: Create schema_versions table (matches dbx model, whose
        // table name is pluralized by default)
        Queries: []string{`
            CREATE TABLE schema_versions (
                number integer NOT NULL,
                comment text NOT NULL,
                PRIMARY KEY ( number )
            )`},
        Version:        1,
        VersionComment: "initial version (schema_versions table)",
    },
    {
        // Version 2: Create your application tables
        Queries: []string{`
            CREATE TABLE users (
                id serial PRIMARY KEY,
                email varchar(255) NOT NULL UNIQUE,
                created_at timestamp NOT NULL DEFAULT NOW()
            )`},
        Version:        2,
        VersionComment: "create users table",
    },
    {
        // Version 3: Add columns, modify schema, etc.
        Queries: []string{
            "ALTER TABLE users ADD COLUMN name varchar(100)",
            "CREATE INDEX idx_users_email ON users(email)",
        },
        Version:        3,
        VersionComment: "add name column and email index",
    },
}
```

### Step 5: Run Migrations

```go
import (
    "context"

    "github.com/amwolff/simplemigrations"
)

func SetupDatabase(ctx context.Context, source string) (*DB, error) {
    db, err := Open("pgx", source)
    if err != nil {
        return nil, err
    }

    // Without a temporary schema, there is nothing to clean up.
    _, err = simplemigrations.MigrateToLatestWithSchema(
        ctx,
        simplemigrations.NopLogger{},  // Or your logger
        NewDBAdapter(db),
        "",     // empty = default schema
        false,  // not temporary
        Migrations,
        retryOnFreshDatabase(),
    )
    if err != nil {
        _ = db.Close()
        return nil, err
    }

    return db, nil
}
```

### Step 6: Isolate Tests

Give every test its own temporary schema. The library sets `search_path` only on the connection that runs the migrations, so set it in the connection string to cover the whole pool:

```go
import (
    "context"
    "net/url"
    "strings"
    "testing"

    "github.com/amwolff/simplemigrations"
    "github.com/jackc/pgx/v5"
)

func SetupTestDatabase(t *testing.T, source, schema string) *DB {
    t.Helper()

    // Not t.Context(), which is canceled before the t.Cleanup functions run.
    ctx := context.Background()

    u, err := url.Parse(source)
    if err != nil {
        t.Fatal(err)
    }
    q := u.Query()
    q.Set("search_path", pgx.Identifier{schema}.Sanitize())
    u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20") // pgx doesn't decode + as a space

    db, err := Open("pgx", u.String())
    if err != nil {
        t.Fatal(err)
    }
    t.Cleanup(func() { _ = db.Close() })

    cleanup, err := simplemigrations.MigrateToLatestWithSchema(
        ctx,
        simplemigrations.NopLogger{},
        NewDBAdapter(db),
        schema,  // isolated schema
        true,    // temporary = cleanup drops schema
        Migrations,
        retryOnFreshDatabase(),
    )
    if err != nil {
        t.Fatal(err)
    }
    t.Cleanup(func() {
        if err := cleanup(); err != nil {
            t.Error(err)
        }
    })

    return db
}
```

If you can't change the connection string, call `SetSearchPathTo` at the start of every transaction instead.

## Migration Best Practices

1. **First migration creates schema_versions table** - Must match your dbx model definition
2. **Migrations are ordered by version** - The library validates this automatically
3. **Each migration has unique version** - Duplicates cause errors
4. **Migrations are idempotent when re-run** - Already-applied versions are skipped
5. **All pending migrations share one transaction** - They are applied together or not at all, so avoid statements that can't run in a transaction, such as `CREATE INDEX CONCURRENTLY`
6. **Keep migrations immutable** - Never modify a migration after it's been applied
7. **Test with temporary schemas** - Use `MigrateToLatestWithSchema` with `temporary=true`
8. **Don't downgrade** - A build that knows fewer migrations than the database has applied fails with an error

## Logger Implementation

```go
type SlogLogger struct {
    logger *slog.Logger
}

func (l *SlogLogger) Debug(ctx context.Context, msg string, args ...any) {
    l.logger.DebugContext(ctx, msg, args...)
}

func (l *SlogLogger) Info(ctx context.Context, msg string, args ...any) {
    l.logger.InfoContext(ctx, msg, args...)
}

func (l *SlogLogger) Warn(ctx context.Context, msg string, args ...any) {
    l.logger.WarnContext(ctx, msg, args...)
}
```

## Complete Example

See [`simplemigrations_test.go`](https://github.com/amwolff/simplemigrations/blob/main/simplemigrations_test.go) and [`internal/fruitsdbx`](https://github.com/amwolff/simplemigrations/tree/main/internal/fruitsdbx) for a complete working example that demonstrates:

- DBX schema definition with `schema_version` model
- Generated Go code and SQL schema
- Adapter implementation
- Migration definitions
- Usage with `MigrateToLatestWithSchema`
