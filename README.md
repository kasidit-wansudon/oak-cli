# oak-cli

All-in-one developer CLI for the OakStack ecosystem. Wraps common tasks: database migrations, deployments, code generation, config management, and secret rotation.

[![Go Version](https://img.shields.io/badge/Go-1.21+-blue)](https://golang.org)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

## Installation

```bash
go install github.com/kasidit-wansudon/oak-cli/cmd/oak@latest
```

## Command Tree

```
oak
├── db
│   ├── migrate up           # Run pending migrations
│   ├── migrate down [N]     # Rollback N steps
│   ├── migrate status       # Show migration status
│   ├── migrate create NAME  # Create new migration file
│   ├── diff                 # Compare two DB schemas
│   └── seed [SEEDER]        # Run database seeder
│
├── deploy
│   ├── run [--env ENV]      # Deploy to environment
│   ├── rollback [--env ENV] # Rollback to previous release
│   ├── releases             # List releases
│   └── status               # Current deploy status
│
├── generate
│   ├── crud MODEL           # Generate CRUD controller+model+migration
│   ├── api RESOURCE         # Generate API controller+resource+test
│   ├── module NAME          # Generate full Laravel module scaffold
│   └── sdk SPEC_FILE        # Generate Go SDK from OpenAPI spec
│
├── config
│   ├── get NS KEY           # Get config value
│   ├── set NS KEY VALUE     # Set config value
│   ├── list NS              # List all keys in namespace
│   └── delete NS KEY        # Delete config key
│
├── secret
│   ├── rotate [NAME]        # Rotate secret(s)
│   ├── verify               # Verify all secrets valid
│   └── history              # Rotation history
│
└── health
    ├── check                # Check all services
    └── status               # Current status summary
```

## Configuration File

```yaml
# .oak.yaml (project root)
project: my-laravel-app
framework: laravel              # laravel | go | nodejs

database:
  default: mysql
  connections:
    mysql:
      driver: mysql
      host: "${DB_HOST}"
      port: 3306
      database: "${DB_DATABASE}"
      username: "${DB_USERNAME}"
      password: "${DB_PASSWORD}"

deploy:
  config: ./deploy.yaml         # references deploy-kit config

config_vault:
  url: "http://vault-server:8080"
  token: "${VAULT_TOKEN}"

migrations_dir: ./database/migrations
generators_dir: ./stubs
```

## `oak generate crud Product` Output

```
Generated files:
  app/Models/Product.php
  app/Http/Controllers/Api/ProductController.php
  app/Http/Resources/ProductResource.php
  app/Http/Requests/ProductRequest.php
  database/migrations/2026_04_11_000001_create_products_table.php
  tests/Feature/Api/ProductTest.php
  routes/api.php          <- appended: Route::apiResource('products', ProductController::class)
```

## `oak db diff` Output

```bash
oak db diff --from mysql://dev:3306/myapp --to mysql://staging:3306/myapp

Schema diff (dev → staging):
  + Table: products (missing in staging)
  ~ Table: users
      + Column: last_login_ip VARCHAR(45)
      + Index: idx_email_verified (email, email_verified_at)
  ~ Table: orders
      ~ Column: status: ENUM added 'refunded'

Migration SQL (3 changes):
  1. CREATE TABLE products (...)
  2. ALTER TABLE users ADD COLUMN last_login_ip VARCHAR(45)
  3. ALTER TABLE orders MODIFY COLUMN status ENUM(...)
```

## Project Structure

```
oak-cli/
├── cmd/oak/main.go
├── commands/
│   ├── db/
│   │   ├── migrate.go
│   │   ├── diff.go
│   │   └── seed.go
│   ├── deploy/deploy.go
│   ├── generate/
│   │   ├── crud.go
│   │   ├── api.go
│   │   └── module.go
│   ├── config/config.go
│   ├── secret/secret.go
│   └── health/health.go
├── stubs/
│   ├── laravel/
│   │   ├── model.stub
│   │   ├── controller.stub
│   │   └── migration.stub
│   └── go/
│       └── handler.stub
└── .oak.yaml
```

## Related Projects

- [go-db-migrator](https://github.com/kasidit-wansudon/go-db-migrator)
- [deploy-kit](https://github.com/kasidit-wansudon/deploy-kit)
- [mysql-schema-diff](https://github.com/kasidit-wansudon/mysql-schema-diff)
- [go-config-vault](https://github.com/kasidit-wansudon/go-config-vault)

## License

MIT
