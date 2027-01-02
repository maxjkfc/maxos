SQLC_IMAGE := sqlc/sqlc:1.31.1
# sqlc writes each context's generated code into a directory named dbgen.
SQLC_GENERATED := ':(glob)app/**/dbgen/**'
# The URLs carry no password: a password containing "/", "@" or "%" would break
# URL parsing. pgx reads it from PGPASSWORD, which LOAD_ENV sets.
TEST_DB_URL := postgres://maxos@127.0.0.1:55432/maxos_test?sslmode=disable
DEV_DB_URL := postgres://maxos@127.0.0.1:55432/maxos?sslmode=disable

# Load .env (if present) for every recipe and hand its POSTGRES_PASSWORD to
# libpq-style clients (pgx, psql) as PGPASSWORD.
SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c
LOAD_ENV := set -a; [ -f .env ] && . ./.env; set +a; export PGPASSWORD="$$POSTGRES_PASSWORD";

.PHONY: up down migrate view view-tailnet record-tailnet record-up record-down record-migrate sqlc sqlc-check test-db trial-db backup backup-check restore check tunnel-up

up:
	docker compose up -d --wait postgres

down:
	docker compose --profile tunnel --profile record down

migrate:
	$(LOAD_ENV) MAXOS_DATABASE_URL="$(DEV_DB_URL)" go run . migrate

# Shows the pages on this machine only (http://127.0.0.1:8090/app/), of the database that
# MAXOS_DB_NAME in .env names. Ctrl-C stops it.
view: up
	$(LOAD_ENV) MAXOS_DATABASE_URL="postgres://maxos@127.0.0.1:55432/$${MAXOS_DB_NAME:?set MAXOS_DB_NAME in .env}?sslmode=disable" go run . view

# The same pages for a phone, through `tailscale serve`, which this does not run (see
# README). Only the account that MAXOS_TAILSCALE_LOGIN names in .env gets in.
view-tailnet: up
	$(LOAD_ENV) MAXOS_DATABASE_URL="postgres://maxos@127.0.0.1:55432/$${MAXOS_DB_NAME:?set MAXOS_DB_NAME in .env}?sslmode=disable" go run . view tailnet

# view-tailnet, and the owner can note expenses as drafts and confirm them: the one way
# the pages write (see README). Run this or view-tailnet, not both: they share the port.
record-tailnet: up
	$(LOAD_ENV) MAXOS_DATABASE_URL="postgres://maxos@127.0.0.1:55432/$${MAXOS_DB_NAME:?set MAXOS_DB_NAME in .env}?sslmode=disable" go run . view tailnet --record

# record-tailnet in a container that starts again by itself: after a crash, and when
# Docker starts. Run it again after an update to build and start the new version. It
# does not migrate: run `make record-migrate` first when the update has a migration.
# It waits until the pages listen, and fails when they do not: `docker compose logs
# record` says why.
record-up: up
	@$(LOAD_ENV) : "$${MAXOS_TAILSCALE_HOST:?set MAXOS_TAILSCALE_HOST in .env}" "$${MAXOS_TAILSCALE_LOGIN:?set MAXOS_TAILSCALE_LOGIN in .env}"
	docker compose --profile record up -d --build --wait record

record-down:
	docker compose --profile record rm -sf record

# Migrates the database that the record service uses, which MAXOS_DB_NAME names: `make
# migrate` is of the database maxos whatever that says.
record-migrate: up
	docker compose --profile record run --rm --build record migrate

sqlc:
	docker run --rm -v "$(CURDIR):/src" -w /src $(SQLC_IMAGE) generate

# Regenerates, then fails if the generated code differs from what git holds
# (stage or commit regenerated files first) or if any of it is untracked.
sqlc-check: sqlc
	git diff --exit-code -- $(SQLC_GENERATED)
	@untracked="$$(git ls-files --others --exclude-standard -- $(SQLC_GENERATED))"; \
	if [ -n "$$untracked" ]; then \
		echo "untracked sqlc output (git add it):" >&2; echo "$$untracked" >&2; exit 1; \
	fi

test-db: up
	$(LOAD_ENV) docker compose exec -T postgres psql -U maxos -d postgres -tAc \
		"SELECT 1 FROM pg_database WHERE datname = 'maxos_test'" | grep -q 1 \
		|| docker compose exec -T postgres psql -U maxos -d postgres -c "CREATE DATABASE maxos_test"

# Makes maxos_trial, a copy of the real database to try the bookkeeping tools on
# (MAXOS_DB_NAME in .env). It fails when there is one already: drop it first. The
# pictures of the drafts are left out, as of a backup: nothing deletes them there. The
# service is stopped, so that it does not migrate the copy before it is filled: start it
# again afterwards.
trial-db: up
	docker compose stop maxos
	docker compose exec -T postgres createdb -U maxos maxos_trial
	docker compose exec -T postgres sh -c \
		'set -o pipefail; pg_dump -U maxos -Fc --exclude-table-data=fin_scan_picture --exclude-table-data=fin_scan_draft maxos | pg_restore -U maxos -d maxos_trial --exit-on-error' \
		|| { docker compose exec -T postgres dropdb -U maxos --force maxos_trial; exit 1; }

# Writes the real ledger to a file in MAXOS_BACKUP_DIR (default ~/maxos-backups) and checks
# that the file restores.
backup: up
	$(LOAD_ENV) scripts/backup.sh backup

# Restores FILE aside, compares it with the file, and drops it.
backup-check: up
	scripts/backup.sh check "$(FILE)"

# Restores FILE into the new database DB. See docs/design/m6-review.md for how to use it.
restore: up
	scripts/backup.sh restore "$(FILE)" "$(DB)"

check: test-db
	go vet ./...
	golangci-lint run
	$(LOAD_ENV) MAXOS_TEST_DATABASE_URL="$(TEST_DB_URL)" go test ./...
	$(MAKE) sqlc-check

tunnel-up:
	docker compose --profile tunnel up -d --build
