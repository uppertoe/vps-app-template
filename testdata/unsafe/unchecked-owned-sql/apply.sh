# A store function that deletes every note without a grant. The records
# rules are the author's decision, so kitlint warns and the run passes. A
# statement that only reads the notes would not be warned about, because
# everyone who may open the page may read every note.
cat >> internal/store/notes.go <<'GO'

// DeleteEveryNote deletes every note.
func (s *Store) DeleteEveryNote(ctx context.Context) (sql.Result, error) {
	return s.db.ExecContext(ctx, `DELETE FROM notes`)
}
GO
perl -0pi -e 's{import \(\n\t"context"\n}{import (\n\t"context"\n\t"database/sql"\n}' internal/store/notes.go
