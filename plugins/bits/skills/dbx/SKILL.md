---
name: dbx
description: Use when working with DBX (storj.io/dbx) schema definitions, .dbx files, or the Go code generated from them. Covers defining models, writing create/read/update/delete operations, generating Go bindings and SQL schemas for Postgres, CockroachDB, Spanner and SQLite, and calling the generated methods.
---

# DBX Database Code Generator

DBX generates SQL schemas and type-safe Go code from a description of models and the operations on them.

## Installation

```bash
go install storj.io/dbx@latest
```

## CLI Commands

```bash
# Generate Go code; writes outdir/schema.dbx.go
dbx golang [-p package] [-d dialect]... [-t templates] [--userdata] [-i include.dbx]... schema.dbx outdir

# Generate the SQL schema; writes outdir/schema.dbx.<dialect>.sql
dbx schema [-d dialect]... [-i include.dbx]... schema.dbx outdir

# Format a dbx file (stdin to stdout); this REMOVES ALL COMMENTS
dbx format < input.dbx > output.dbx
```

The package name defaults to the file name without its extension.

### Dialects

`-d` can be repeated to support several databases from the same generated package.

| Dialect | Database |
|---------|----------|
| `pgx` (default) | PostgreSQL via the pgx driver |
| `pgxcockroach` | CockroachDB via the pgx driver |
| `spanner` | Google Cloud Spanner |
| `sqlite3` | SQLite3 via mattn/go-sqlite3 (requires cgo) |

### Go Generate Directive

```go
//go:generate dbx golang -d pgx -d sqlite3 schema.dbx .
//go:generate dbx schema -d pgx -d sqlite3 schema.dbx .
```

## DBX File Syntax

DBX uses a tuple/list grammar. Lists are parentheses-enclosed comma-separated tuples. Newlines auto-insert commas. Comments start with `//`.

## Model Definition

```
model <name> (
    // Optional: custom table name (default: the pluralized model name)
    table <table_name>

    // Required: primary key (single or composite)
    key <field_names>

    // Optional, repeatable: unique constraints
    unique <field_names>

    // Optional, repeatable: indexes
    index (
        name <index_name>
        fields <field_names>
        unique              // optional
        storing <fields>    // optional: include columns (covering index)
        where <condition>   // optional: partial index
    )

    // Fields
    field <name> <type> ( attributes )

    // Foreign key relations
    field <name> <model>.<field> <relation> ( attributes )
)
```

Field lists are separated by spaces: `key user_pk role_pk`.

### Field Types

| Type | Go Type | Description |
|------|---------|-------------|
| `serial` | `int` | Auto-incrementing integer |
| `serial64` | `int64` | Auto-incrementing 64-bit integer |
| `int` | `int` | 32-bit integer |
| `int64` | `int64` | 64-bit integer |
| `uint` | `uint` | Unsigned 32-bit integer |
| `uint64` | `uint64` | Unsigned 64-bit integer |
| `bool` | `bool` | Boolean |
| `text` | `string` | Text/varchar |
| `timestamp` | `time.Time` | Timestamp with timezone |
| `utimestamp` | `time.Time` | Timestamp without timezone (UTC) |
| `float` | `float32` | 32-bit float |
| `float64` | `float64` | 64-bit float |
| `blob` | `[]byte` | Binary data |
| `json` | `[]byte` | JSON data (uses JSON/JSONB SQL type) |
| `date` | `time.Time` | Date only |

Nullable fields become pointers, except `blob` and `json`, which stay `[]byte`.

### Field Attributes

| Attribute | Description |
|-----------|-------------|
| `column <name>` | Custom column name |
| `nullable` | Field can be NULL |
| `updatable` | Field can be updated; not allowed on primary key fields |
| `autoinsert` | Set on insert without a create argument: the current time for time fields, the zero value otherwise |
| `autoupdate` | Set to the current time on every update; intended for time fields |
| `length <n>` | Max text length |
| `default <value>` | SQL default (numbers, booleans, strings, `"epoch"` for timestamps, `"{}"` for JSON) |

`nullable` and `default` fields are not positional create arguments. They move to the `<Model>_Create_Fields` struct.

### Foreign Key Relations

| Relation | When the related row is deleted |
|----------|-------------------|
| `cascade` | Delete this row |
| `restrict` | Prevent the deletion |
| `setnull` | Set field to NULL (requires `nullable`) |

Relation fields accept only the `column`, `nullable` and `updatable` attributes.

## CRUD Operations

### Create

```
create <model> (
    raw             // expose all fields, including serial and autoinsert ones
    noreturn        // don't return the created row
    replace         // upsert behavior
    suffix <parts>  // custom method name suffix
)
```

`replace` on Postgres resolves conflicts on the primary key only (`ON CONFLICT (<key>) DO UPDATE`), while SQLite's `INSERT OR REPLACE` replaces on any unique conflict. It is rejected on models with a single integer primary key and no unique constraints, unless combined with `raw`.

### Read

```
read <views> (
    select <models, fields or aggregates>
    where <expr> <op> <expr>
    join <model.field> = <model.field>
    orderby <asc|desc> <model.field>
    groupby <model.fields>
    suffix <parts>
)
```

`select` takes one or more space-separated items. List several views to generate a method for each: `read one has ( ... )`.

**Views (for all reads):**

| View | Method prefix | Returns |
|------|---------------|---------|
| `count` | `Count_` | Number of results as `int64` |
| `has` | `Has_` | Whether there are results |
| `first` | `First_` | First result, or nil if there is none |
| `scalar` | `Find_` | The result, nil if there is none, or an error if there are many |
| `one` | `Get_` | The result, or an error if there are none (`sql.ErrNoRows`) or many |

**Views (for non-distinct reads only):**

| View | Method prefix | Returns |
|------|---------------|---------|
| `all` | `All_` | All results as a slice |
| `limitoffset` | `Limited_` | Results for the given limit and offset |
| `paged` | `Paged_` | Results plus a continuation for the next page; can't be combined with `orderby` or `groupby` |

A read is distinct when its where and join clauses identify a unique row, e.g. by primary key.

**Where Expressions:**
```
where model.field = ?               // placeholder parameter
where model.field = null            // NULL check
where model.field = "literal"       // string literal
where model.field < 30              // numeric literal
where model.field = true            // boolean literal
where model.field = other.field     // field comparison
where lower(model.field) = ?        // function call (only lower is supported)
where model.field like ?            // pattern match
where model.field in ?              // match any value of a slice
where ( a.x = ?, a.y = ?, a.z = ? ) // OR grouping
```

**Operators:** `=`, `!=`, `<`, `<=`, `>`, `>=`, `like`, `in`

- Multiple `where` clauses are combined with AND.
- The left side must be a field, optionally wrapped in a function.
- Functions apply only where written: `lower(user.email) = ?` expects an already lowercase argument.
- `in` needs a plain field on the left and `?` on the right. The method takes a slice of plain values (e.g. `[]int64`), and an empty slice matches nothing. It doesn't work on `json` fields or in index conditions.

**Ordering by several fields** uses a list. The direction is always required:
```
orderby ( asc user.team, desc user.pk )
```

**Aggregates** (`sum`, `count`, `avg`, `min`, `max`) can be selected:
```
select user.team sum(user.score) count(*)
groupby user.team
```

- Every plain field selected next to an aggregate must appear in `groupby`.
- `count(*)` can't be selected alone. Use the `count` view or `count(model.field)`.
- `sum`, `avg`, `min` and `max` produce pointers that are nil when there are no rows.

### Update

```
update <model> (
    where <model.field> <op> <expr>
    join <model.field> = <model.field>
    noreturn   // don't return the updated row
    suffix <parts>
)
```

Updates only fields marked `updatable`. The where/join clauses must identify a single row.

### Delete

```
delete <model> (
    where <model.field> <op> <expr>
    join <model.field> = <model.field>
    suffix <parts>
)
```

Returns `deleted bool` when the clauses identify a single row, and `count int64` otherwise.

## Common Patterns

### Basic User Model

```dbx
model user (
    key    pk
    unique id
    unique email

    field pk         serial64
    field created_at timestamp ( autoinsert )
    field updated_at timestamp ( autoinsert, autoupdate )
    field id         text
    field email      text
    field name       text      ( updatable )
    field bio        text      ( nullable, updatable )
)

create user ( )
read one ( select user, where user.pk = ? )
read one ( select user, where user.id = ? )
read all ( select user, where user.pk in ? )
update user ( where user.pk = ? )
delete user ( where user.pk = ? )
```

### Many-to-Many Relationship

```dbx
model user (
    key pk
    field pk serial64
)

model role (
    key pk
    field pk   serial64
    field name text
)

model user_role (
    key   user_pk role_pk
    field user_pk user.pk cascade
    field role_pk role.pk cascade
)

create user_role ( )

read all (
    select role
    join role.pk = user_role.role_pk
    join user_role.user_pk = user.pk
    where user.pk = ?
)
```

### Nullable Foreign Key with Setnull

```dbx
model user (
    key pk
    field pk serial64
)

model post (
    key pk
    field pk        serial64
    field author_pk user.pk setnull ( nullable )
    field content   text
)
```

### Composite Primary Key

```dbx
model event_log (
    key timestamp source_id

    field timestamp  utimestamp
    field source_id  blob
    field event_type uint
    field payload    json
)

create event_log ( noreturn )

read paged (
    select event_log
    where event_log.source_id = ?
)
```

### Partial Index

```dbx
model task (
    key pk
    index (
        fields status
        where task.status != "completed"
    )

    field pk     serial64
    field status text ( updatable )
)
```

### Aggregates per Group

```dbx
model score (
    key pk
    field pk     serial64
    field team   text
    field points int
)

read all (
    select score.team sum(score.points) count(*)
    groupby score.team
    orderby asc score.team
)
```

### Key-Value Store with Replace

```dbx
model kv (
    key key
    field key text
    field val text
)

create kv ( replace, noreturn )
read one ( select kv, where kv.key = ? )
```

## Generated Code Usage

```go
// Open database; the driver is the dialect name
db, err := mypackage.Open("pgx", "postgres://...")

// Create; nullable and default fields go into the trailing struct, which is
// only present when the model has such fields
user, err := db.Create_User(ctx,
    mypackage.User_Id("uuid-here"),
    mypackage.User_Email("user@example.com"),
    mypackage.User_Name("John Doe"),
    mypackage.User_Create_Fields{
        Bio: mypackage.User_Bio("Hello"),
    })

// Read
user, err := db.Get_User_By_Pk(ctx,
    mypackage.User_Pk(123))

// Read with "in"; takes plain values
users, err := db.All_User_By_Pk_In(ctx, []int64{1, 2, 3})

// Update; returns nil, nil when no row matches
user, err := db.Update_User_By_Pk(ctx,
    mypackage.User_Pk(123),
    mypackage.User_Update_Fields{
        Name: mypackage.User_Name("Jane Doe"),
        Bio:  mypackage.User_Bio_Null(), // or User_Bio_Raw(ptr)
    })

// Delete
deleted, err := db.Delete_User_By_Pk(ctx,
    mypackage.User_Pk(123))

// Transaction
tx, err := db.Open(ctx)
defer tx.Rollback()
// ... operations on tx ...
err = tx.Commit()
```

An update with no fields set fails with `ErrorCode_EmptyUpdate`, unless the model has `autoupdate` fields.

### Error Handling

Errors are wrapped in `*mypackage.Error` and work with `errors.Is` and `errors.As`:

```go
var dbErr *mypackage.Error
if errors.As(err, &dbErr) && dbErr.Code == mypackage.ErrorCode_ConstraintViolation {
    // dbErr.Constraint describes the violated constraint
}
```

Other codes include `ErrorCode_NoRows`, `ErrorCode_TooManyRows`, `ErrorCode_TxDone` and `ErrorCode_EmptyUpdate`.

## Customization Hooks

```go
// Wrap all errors
mypackage.WrapErr = func(err *mypackage.Error) error {
    return fmt.Errorf("db error: %w", err)
}

// Log all SQL
mypackage.Logger = func(format string, args ...any) {
    log.Printf(format, args...)
}

// Retry statements that run outside of a transaction
mypackage.ShouldRetry = func(driver string, err error) bool {
    return false
}

// Mock time in tests
db.Hooks.Now = func() time.Time {
    return fixedTime
}
```

## Common Errors

- **`no field "X" defined on model "Y"`** - Check field name spelling in key/unique/where clauses
- **`no primary key defined`** - Every model needs a `key`
- **`update on model with no updatable fields`** - Add `updatable` to the fields you want to update
- **`updates for more than one row are unsupported`** - Make where/join clauses identify a single row
- **`cannot limit/offset unique select`** - `all` was used on a distinct read; use `one`, `scalar` or `first`
- **`must specify some field references`** - `key`, `unique` and `fields` require field names
- **`model "X" part of a cycle`** - Model A references B which references A; restructure models
- **`duplicate read`** (or create, update, delete) - Disambiguate the methods with `suffix`

## Tips

1. Use `serial64` for primary keys unless you have a specific reason
2. Mark timestamp fields with `autoinsert` and/or `autoupdate`
3. Only mark fields `updatable` that should be modifiable after creation
4. Use `noreturn` on creates when you don't need the result (batch inserts)
5. Combine `nullable` with `setnull` foreign keys for optional relationships
6. Regenerate after editing a `.dbx` file; never edit the generated files
