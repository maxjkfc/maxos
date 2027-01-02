#!/usr/bin/env bash
# Backs the real ledger up and restores it; run it through make (see the README).
#
#   backup.sh backup            write the ledger to a new file, and check the file
#   backup.sh check FILE        restore the file aside, compare, and drop what was restored
#   backup.sh restore FILE DB   restore the file into the new database DB
#
# None of them writes to a database that exists.
set -euo pipefail

# The pictures of the drafts are left out: they are deleted once the drafts are dealt with,
# and a backup would keep them. A dump names them so that they are not in it.
left_out=(--exclude-table-data=fin_scan_picture --exclude-table-data=fin_scan_draft)

pg() { docker compose exec -T postgres "$@"; }

# The lines of a dump, sorted, since the order of the tables is not kept, and without
# what differs between two dumps of the same data: comments and the word of \restrict.
data() { sed -e '/^--/d' -e '/^\\restrict /d' -e '/^\\unrestrict /d' | LC_ALL=C sort; }

aside=""      # a database that is dropped at the end
tmp=""        # a directory that is
unfinished="" # a file that is

# Every step is tried, whichever fails: the files are of the whole ledger.
clean() {
	local code=$?
	trap - EXIT
	set +e
	if [ -n "$tmp" ]; then rm -rf "$tmp" || code=1; fi
	if [ -n "$unfinished" ]; then rm -f "$unfinished" || code=1; fi
	if [ -n "$aside" ] && ! pg dropdb -U maxos --if-exists --force "$aside" </dev/null; then
		echo "the database $aside is left: drop it" >&2
		code=1
	fi
	exit "$code"
}
trap clean EXIT
trap "exit 130" INT
trap "exit 143" TERM HUP

# Restores the file $1 into the new database $2, which is dropped at the end unless the
# caller clears aside.
fill() {
	pg createdb -U maxos -T template0 "$2" </dev/null
	aside="$2" # only now: before, it could be one that exists
	pg pg_restore -U maxos -d "$2" --exit-on-error <"$1"
}

check() {
	tmp="$(mktemp -d)" # only its owner can read it
	fill "$1" "maxos_backup_check_$$"
	pg pg_restore --data-only -f - <"$1" | data >"$tmp/file"
	# It warns of tables that refer to themselves, which does not matter here.
	if ! pg pg_dump -U maxos --data-only "${left_out[@]}" "$aside" 2>"$tmp/errors" | data >"$tmp/restored"; then
		cat "$tmp/errors" >&2
		return 1
	fi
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
	pg pg_dump -U maxos -Fc "${left_out[@]}" maxos >"$unfinished"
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
	aside=""
	echo "restored into $3"
	;;
*) usage ;;
esac
