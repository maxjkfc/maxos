#!/usr/bin/env bash
# Backs the real ledger up and restores it; run it through make (see the README).
#
#   backup.sh backup            write the ledger to a new file, and check the file
#   backup.sh check FILE        restore the file aside, compare, and drop what was restored
#   backup.sh restore FILE DB   restore the file into the new database DB
#
# None of them writes to a database that exists.
set -euo pipefail

pg() { docker compose exec -T postgres "$@"; }

# The lines of a dump, sorted, since the order of the tables is not kept, and without
# what differs between two dumps of the same data: comments and the word of \restrict.
data() { sed -e '/^--/d' -e '/^\\restrict /d' -e '/^\\unrestrict /d' | LC_ALL=C sort; }

# Restores the file $1 into the new database $2, and leaves no database when it fails.
fill() {
	pg createdb -U maxos -T template0 "$2"
	if ! pg pg_restore -U maxos -d "$2" --exit-on-error <"$1"; then
		pg dropdb -U maxos --force "$2"
		return 1
	fi
}

aside=""
tmp=""
unfinished=""
clean() {
	[ -z "$aside" ] || pg dropdb -U maxos --if-exists --force "$aside"
	[ -z "$tmp" ] || rm -rf "$tmp"
	[ -z "$unfinished" ] || rm -f "$unfinished"
}
trap clean EXIT

check() {
	tmp="$(mktemp -d)" # only its owner can read it
	aside="maxos_backup_check_$$"
	fill "$1" "$aside"
	pg pg_restore --data-only -f - <"$1" | data >"$tmp/file"
	pg pg_dump -U maxos --data-only "$aside" 2>/dev/null | data >"$tmp/restored"
	if ! cmp -s "$tmp/file" "$tmp/restored"; then
		echo "what was restored is not what the file holds" >&2
		return 1
	fi
	pg psql -U maxos -d "$aside" -v ON_ERROR_STOP=1 -tA <<-'SQL'
		SELECT format('the file restores: %s confirmed, %s drafts, schema %s',
			count(*) FILTER (WHERE status = 'confirmed'), count(*) FILTER (WHERE status = 'draft'),
			(SELECT max(version_id) FROM goose_db_version))
		FROM fin_transaction
	SQL
}

usage() {
	echo "usage: make backup | make backup-check FILE=<backup> | make restore FILE=<backup> DB=<new database>" >&2
	exit 1
}

case "${1:-}" in
backup)
	umask 077
	dir="${MAXOS_BACKUP_DIR:-$HOME/maxos-backups}"
	mkdir -p "$dir"
	file="$dir/maxos-$(date +%Y%m%d-%H%M%S).dump"
	unfinished="$file.part"
	pg pg_dump -U maxos -Fc maxos >"$unfinished"
	check "$unfinished"
	mv "$unfinished" "$file"
	unfinished=""
	echo "backed up to $file"
	;;
check)
	[ -f "${2:-}" ] || usage
	check "$2"
	;;
restore)
	[ -f "${2:-}" ] && [ -n "${3:-}" ] || usage
	fill "$2" "$3"
	echo "restored into $3"
	;;
*) usage ;;
esac
