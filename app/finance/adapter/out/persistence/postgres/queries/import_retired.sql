-- name: InsertImportRetired :execrows
INSERT INTO fin_import_retired DEFAULT VALUES ON CONFLICT (single) DO NOTHING;

-- name: GetImportRetired :one
SELECT retired_at FROM fin_import_retired;
